//! End-to-end UDS integration test: spawn `serve_unix`, connect a tonic
//! client over the Unix socket (custom tower connector, as in tonic 0.14's
//! `Endpoint::connect_with_connector`), exercise Handshake + Compress
//! (Lite applied, Caveman passthrough), then shut down and verify the
//! socket file is unlinked.

use std::path::PathBuf;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use tonic::transport::Endpoint;
use tonic::Request;
use zroute_dataplane::grpc::{serve_unix, DataplaneService};
use zroute_dataplane::pb::dataplane_client::DataplaneClient;
use zroute_dataplane::pb::{
    Capability, CompressRequest, CompressionBudget, CompressionMode, CompressionStrategy,
    HandshakeRequest, Outcome, RequestMeta,
};

#[tokio::test]
async fn uds_handshake_and_compress() {
    // Per-test subdirectory under the temp dir (never socket-directly-in-/tmp:
    // serve_unix manages parent-dir permissions). Path stays well under the
    // ~107-byte sun_path limit.
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .expect("system time must be after UNIX_EPOCH")
        .as_nanos();
    let dir: PathBuf = std::env::temp_dir().join(format!(
        "zroute-test-{}-{}",
        std::process::id(),
        nanos % 100_000_000
    ));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).expect("failed to create per-test socket directory");
    let path: PathBuf = dir.join("dataplane.sock");
    assert!(
        path.as_os_str().len() < 100,
        "UDS socket path too long for sun_path: {}",
        path.display()
    );

    let (tx, rx) = tokio::sync::oneshot::channel::<()>();
    let mut server = tokio::spawn(serve_unix(path.clone(), DataplaneService::new(), async move {
        let _ = rx.await;
    }));

    // Poll for the socket file (up to ~5s); fail fast if the server exits early.
    let deadline = Instant::now() + Duration::from_secs(5);
    while !path.exists() {
        if server.is_finished() {
            let status = (&mut server).await;
            panic!(
                "serve_unix exited before creating socket {}: {status:?}",
                path.display()
            );
        }
        assert!(
            Instant::now() < deadline,
            "timed out (5s) waiting for UDS socket {} to appear",
            path.display()
        );
        tokio::time::sleep(Duration::from_millis(10)).await;
    }

    // Connect the tonic client over UDS (retry up to ~5s to cover any bind race).
    let mut client = {
        let deadline = Instant::now() + Duration::from_secs(5);
        loop {
            let connector_path = path.clone();
            let connector = tower::service_fn(move |_: tonic::transport::Uri| {
                let p = connector_path.clone();
                async move {
                    Ok::<_, std::io::Error>(hyper_util::rt::TokioIo::new(
                        tokio::net::UnixStream::connect(p).await?,
                    ))
                }
            });
            let endpoint =
                Endpoint::try_from("http://[::]:50051").expect("dummy endpoint URI must parse");
            match endpoint.connect_with_connector(connector).await {
                Ok(channel) => break DataplaneClient::new(channel),
                Err(_) if Instant::now() < deadline => {
                    tokio::time::sleep(Duration::from_millis(10)).await;
                }
                Err(e) => panic!(
                    "failed to connect to UDS {} within 5s: {e:?}",
                    path.display()
                ),
            }
        }
    };

    // Handshake: contract v1.0, this crate's version, all four capabilities.
    let handshake = client
        .handshake(Request::new(HandshakeRequest {
            meta: Some(RequestMeta {
                request_id: "uds-test-1".into(),
            }),
        }))
        .await
        .expect("handshake RPC failed")
        .into_inner();
    assert_eq!(handshake.contract_major, 1, "contract_major must be 1");
    assert_eq!(handshake.contract_minor, 0, "contract_minor must be 0");
    assert_eq!(
        handshake.dataplane_version,
        env!("CARGO_PKG_VERSION"),
        "dataplane_version must match CARGO_PKG_VERSION"
    );
    for cap in [
        Capability::ExactHash as i32,
        Capability::SemanticIndex as i32,
        Capability::Tokenizer as i32,
        Capability::Compression as i32,
    ] {
        assert!(
            handshake.capabilities.contains(&cap),
            "capabilities missing {cap:?} (Capability value); got {:?}",
            handshake.capabilities
        );
    }

    // Compress (Lite/Standard): duplicate lines in a user message are
    // deduplicated by the real Phase 3 engine -> APPLIED with fewer
    // bytes and tokens (token gate measured with the fallback estimator).
    let body: Vec<u8> =
        b"{\"messages\":[{\"content\":\"alpha beta\\nalpha beta\\nalpha beta\\ngamma\",\"role\":\"user\"}]}"
            .to_vec();
    let compress = client
        .compress(Request::new(CompressRequest {
            meta: Some(RequestMeta {
                request_id: "uds-test-2".into(),
            }),
            strategy: CompressionStrategy::Lite as i32,
            preset: "".into(),
            mode: CompressionMode::Standard as i32,
            body: body.clone(),
            budget: Some(CompressionBudget {
                max_tokens: 0,
                target_ratio: 0.0,
            }),
        }))
        .await
        .expect("compress RPC failed")
        .into_inner();
    assert_eq!(
        compress.outcome,
        Outcome::Applied as i32,
        "Lite on duplicate lines must be Applied"
    );
    assert_ne!(compress.body, body, "applied body must differ from input");
    let stats = compress.stats.expect("compress stats must be present");
    assert_eq!(stats.bytes_before, body.len() as u64, "bytes_before mismatch");
    assert_eq!(
        stats.bytes_after,
        compress.body.len() as u64,
        "bytes_after mismatch"
    );
    assert!(
        stats.bytes_after < stats.bytes_before,
        "applied output must not grow: {stats:?}"
    );
    assert!(
        stats.tokens_after < stats.tokens_before,
        "applied output must use fewer tokens: {stats:?}"
    );
    let parsed: serde_json::Value =
        serde_json::from_slice(&compress.body).expect("applied body must be valid JSON");
    assert_eq!(parsed["messages"][0]["content"], "alpha beta\ngamma");

    // Caveman is not a v1 engine: fail-open passthrough, unchanged bytes.
    let caveman = client
        .compress(Request::new(CompressRequest {
            meta: Some(RequestMeta {
                request_id: "uds-test-3".into(),
            }),
            strategy: CompressionStrategy::Caveman as i32,
            preset: "".into(),
            mode: CompressionMode::Standard as i32,
            body: body.clone(),
            budget: Some(CompressionBudget {
                max_tokens: 0,
                target_ratio: 0.0,
            }),
        }))
        .await
        .expect("caveman compress RPC failed")
        .into_inner();
    assert_eq!(
        caveman.outcome,
        Outcome::PassthroughUnsupported as i32,
        "Caveman must stay PassthroughUnsupported"
    );
    assert_eq!(caveman.body, body, "caveman body must pass through unchanged");

    // Shutdown: signal, await the server task, verify socket unlink.
    tx.send(()).expect("failed to signal serve_unix shutdown");
    tokio::time::timeout(Duration::from_secs(5), server)
        .await
        .expect("serve_unix did not shut down within 5s")
        .expect("serve_unix task panicked")
        .expect("serve_unix returned an error");
    assert!(
        !path.exists(),
        "UDS socket {} must be unlinked after shutdown",
        path.display()
    );
    let _ = std::fs::remove_dir_all(&dir);
}
