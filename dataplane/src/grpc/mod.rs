use std::collections::BTreeMap;
use std::future::Future;
use std::os::unix::fs::{MetadataExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::sync::Arc;

use rayon::ThreadPool;
use tokio::sync::oneshot;
use tonic::transport::Server;
use tonic::{Request, Response, Status};

use crate::cache::{
    InMemorySemanticIndex, SemanticError, SemanticIndex, canonical_hash, prepare_embedding_input,
};
use crate::compression::{CompressionError, CompressionRegistry};
use crate::pb::dataplane_server::{Dataplane as DataplaneTrait, DataplaneServer};
use crate::pb::*;
use crate::tokenizer::{TokenizerError, count_tokens};

pub struct DataplaneService {
    pub pool: Arc<ThreadPool>,
    pub index: Arc<dyn SemanticIndex>,
    pub compression: Arc<CompressionRegistry>,
}

impl Default for DataplaneService {
    fn default() -> Self {
        Self::new()
    }
}

impl DataplaneService {
    pub fn new() -> Self {
        let threads = std::thread::available_parallelism()
            .map(|n| n.get())
            .unwrap_or(1)
            .min(4);
        let pool = rayon::ThreadPoolBuilder::new()
            .num_threads(threads)
            .build()
            .expect("failed to build rayon pool");
        Self {
            pool: Arc::new(pool),
            index: Arc::new(InMemorySemanticIndex::new()),
            compression: Arc::new(CompressionRegistry::with_defaults()),
        }
    }
}

pub fn socket_path_from_env() -> Result<PathBuf, String> {
    match std::env::var("ZROUTE_DATAPLANE_SOCKET") {
        Ok(p) if !p.is_empty() => return Ok(PathBuf::from(p)),
        _ => {}
    }
    let xdg = std::env::var("XDG_RUNTIME_DIR")
        .map_err(|_| "XDG_RUNTIME_DIR is not set and ZROUTE_DATAPLANE_SOCKET is unset".to_string())?;
    if xdg.is_empty() {
        return Err("XDG_RUNTIME_DIR is empty".to_string());
    }
    Ok(PathBuf::from(xdg).join("zroute").join("dataplane.sock"))
}

fn validate_meta(meta: &Option<RequestMeta>) -> Result<(), Status> {
    match meta {
        Some(meta) if !meta.request_id.trim().is_empty() => Ok(()),
        _ => Err(Status::invalid_argument(
            "meta.request_id must be a non-empty correlation ID",
        )),
    }
}

pub(crate) fn check_request_kind(kind: i32, allow_non_chat: bool) -> Result<(), Status> {
    if allow_non_chat || kind == RequestKind::PlainChat as i32 {
        Ok(())
    } else {
        Err(Status::failed_precondition(
            "semantic operations require PLAIN_CHAT request kind",
        ))
    }
}

async fn run_cpu<T, F>(pool: Arc<ThreadPool>, work: F) -> Result<T, Status>
where
    F: FnOnce() -> Result<T, Status> + Send + 'static,
    T: Send + 'static,
{
    let (tx, rx) = oneshot::channel();
    pool.spawn(move || {
        let _ = tx.send(work());
    });
    match rx.await {
        Ok(result) => result,
        Err(_) => Err(Status::internal("cpu worker closed without a result")),
    }
}

fn semantic_error_status(err: SemanticError) -> Status {
    match err {
        SemanticError::InvalidArgument(message) => Status::invalid_argument(message),
    }
}

/// UID of the current process, read stdlib-only from `/proc/self`.
fn current_euid() -> std::io::Result<u32> {
    Ok(std::fs::metadata("/proc/self")?.uid())
}

/// Decide whether an existing socket parent directory must be tightened to
/// `0700` (`Ok(true)`), left alone (`Ok(false)`), or rejected.
///
/// Owned by the current user: tighten whenever the mode is not exactly
/// `0700`. Owned by someone else: only acceptable with no group/other
/// permissions at all (e.g. a root-owned `0700`/`0500` directory); any
/// group/other access bits are refused because the socket's privacy then
/// cannot be guaranteed by its owner.
fn validate_parent_dir_policy(
    owner_uid: u32,
    my_uid: u32,
    mode: u32,
) -> std::io::Result<bool> {
    if owner_uid == my_uid {
        return Ok((mode & 0o777) != 0o700);
    }
    if (mode & 0o077) != 0 {
        return Err(std::io::Error::new(
            std::io::ErrorKind::PermissionDenied,
            "socket parent directory is not owned by current user and has permissive mode",
        ));
    }
    Ok(false)
}

/// Prepare the socket parent directory (0700) and remove any stale socket.
fn prepare_socket_path(socket: &Path) -> std::io::Result<()> {
    if let Some(parent) = socket.parent()
        && !parent.as_os_str().is_empty()
    {
        if parent.exists() {
            // Existing parent: apply the ownership/mode policy. Owned dirs
            // are tightened to 0700; unowned permissive dirs (e.g. /tmp
            // being used directly as the socket parent) are rejected.
            let meta = std::fs::metadata(parent)?;
            if validate_parent_dir_policy(meta.uid(), current_euid()?, meta.mode())? {
                std::fs::set_permissions(parent, std::fs::Permissions::from_mode(0o700))?;
            }
        } else {
            std::fs::create_dir_all(parent)?;
            std::fs::set_permissions(parent, std::fs::Permissions::from_mode(0o700))?;
        }
    }
    match std::fs::symlink_metadata(socket) {
        Ok(_) => std::fs::remove_file(socket),
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(err) => Err(err),
    }
}

pub async fn serve_unix<F>(
    socket: PathBuf,
    service: DataplaneService,
    shutdown: F,
) -> Result<(), Box<dyn std::error::Error + Send + Sync>>
where
    F: Future<Output = ()> + Send + 'static,
{
    prepare_socket_path(&socket)?;
    let listener = tokio::net::UnixListener::bind(&socket)?;
    std::fs::set_permissions(&socket, std::fs::Permissions::from_mode(0o600))?;
    tracing::info!("dataplane listening on {}", socket.display());

    let (reporter, health_service) = tonic_health::server::health_reporter();
    reporter.set_serving::<DataplaneServer<DataplaneService>>().await;

    let result = Server::builder()
        .add_service(DataplaneServer::new(service))
        .add_service(health_service)
        .serve_with_incoming_shutdown(
            tokio_stream::wrappers::UnixListenerStream::new(listener),
            shutdown,
        )
        .await;

    let _ = std::fs::remove_file(&socket);
    tracing::info!("dataplane stopped; socket unlinked");
    result.map_err(|err| -> Box<dyn std::error::Error + Send + Sync> { Box::new(err) })
}

#[tonic::async_trait]
impl DataplaneTrait for DataplaneService {
    async fn handshake(
        &self,
        request: Request<HandshakeRequest>,
    ) -> Result<Response<HandshakeResponse>, Status> {
        validate_meta(&request.get_ref().meta)?;
        Ok(Response::new(HandshakeResponse {
            contract_major: 1,
            contract_minor: 0,
            dataplane_version: env!("CARGO_PKG_VERSION").to_string(),
            capabilities: vec![
                Capability::ExactHash as i32,
                Capability::SemanticIndex as i32,
                Capability::Tokenizer as i32,
                Capability::Compression as i32,
            ],
        }))
    }

    async fn canonical_hash(
        &self,
        request: Request<CanonicalHashRequest>,
    ) -> Result<Response<CanonicalHashResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        let hash_params: BTreeMap<String, String> = req.hash_params.into_iter().collect();
        let out = run_cpu(self.pool.clone(), move || {
            canonical_hash(&req.body, &req.provider, &req.model, &req.namespace, &hash_params)
                .map_err(|err| Status::invalid_argument(err.to_string()))
        })
        .await?;
        Ok(Response::new(CanonicalHashResponse {
            hash: out.hash,
            canonical_len: out.canonical_len,
        }))
    }

    async fn prepare_embedding_input(
        &self,
        request: Request<PrepareEmbeddingInputRequest>,
    ) -> Result<Response<PrepareEmbeddingInputResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        // Cheap string join/clip; no need to occupy the bounded CPU pool.
        let (clipped_text, truncated) = prepare_embedding_input(&req.texts);
        Ok(Response::new(PrepareEmbeddingInputResponse {
            clipped_text,
            truncated,
        }))
    }

    async fn semantic_search(
        &self,
        request: Request<SemanticSearchRequest>,
    ) -> Result<Response<SemanticSearchResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        check_request_kind(req.request_kind, req.allow_non_chat)?;
        let index = self.index.clone();
        let matches = run_cpu(self.pool.clone(), move || {
            index
                .search(
                    &req.namespace,
                    &req.vector,
                    req.threshold,
                    req.top_k,
                )
                .map_err(semantic_error_status)
        })
        .await?;
        Ok(Response::new(SemanticSearchResponse {
            matches: matches
                .into_iter()
                .map(|m| SemanticMatch {
                    entry_id: m.entry_id,
                    score: m.score,
                })
                .collect(),
        }))
    }

    async fn semantic_upsert(
        &self,
        request: Request<SemanticUpsertRequest>,
    ) -> Result<Response<SemanticUpsertResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        check_request_kind(req.request_kind, req.allow_non_chat)?;
        let index = self.index.clone();
        run_cpu(self.pool.clone(), move || {
            index
                .upsert(
                    &req.namespace,
                    &req.entry_id,
                    &req.vector,
                    req.ttl_seconds,
                )
                .map_err(semantic_error_status)
        })
        .await?;
        Ok(Response::new(SemanticUpsertResponse {}))
    }

    async fn semantic_invalidate(
        &self,
        request: Request<SemanticInvalidateRequest>,
    ) -> Result<Response<SemanticInvalidateResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        let index = self.index.clone();
        let removed = run_cpu(self.pool.clone(), move || {
            index.invalidate(&req.namespace).map_err(semantic_error_status)
        })
        .await?;
        Ok(Response::new(SemanticInvalidateResponse { removed }))
    }

    async fn count_tokens(
        &self,
        request: Request<CountTokensRequest>,
    ) -> Result<Response<CountTokensResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        let out = run_cpu(self.pool.clone(), move || {
            count_tokens(&req.model, &req.tokenizer_hint, &req.texts).map_err(|err| match err {
                TokenizerError::OutOfRange(message) => Status::out_of_range(message),
            })
        })
        .await?;
        Ok(Response::new(CountTokensResponse {
            counts: out.counts,
            total_tokens: out.total_tokens,
            estimated: out.estimated,
        }))
    }

    async fn compress(
        &self,
        request: Request<CompressRequest>,
    ) -> Result<Response<CompressResponse>, Status> {
        let req = request.into_inner();
        validate_meta(&req.meta)?;
        let budget = req.budget.unwrap_or_default();
        let mode = CompressionMode::try_from(req.mode).unwrap_or(CompressionMode::Unspecified);
        let registry = self.compression.clone();
        let out = run_cpu(self.pool.clone(), move || {
            registry
                .process(req.strategy, mode, &req.preset, &req.body, budget.target_ratio)
                .map_err(|err| match err {
                    CompressionError::InvalidArgument(message) => {
                        Status::invalid_argument(message)
                    }
                })
        })
        .await?;
        Ok(Response::new(CompressResponse {
            body: out.body,
            outcome: out.outcome as i32,
            stats: Some(CompressionStats {
                bytes_before: out.bytes_before,
                bytes_after: out.bytes_after,
                tokens_before: out.tokens_before,
                tokens_after: out.tokens_after,
            }),
            detail: out.detail,
        }))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn plain_chat_is_allowed() {
        assert!(check_request_kind(RequestKind::PlainChat as i32, false).is_ok());
    }

    #[test]
    fn unspecified_kind_is_refused() {
        let err = check_request_kind(RequestKind::Unspecified as i32, false).unwrap_err();
        assert_eq!(err.code(), tonic::Code::FailedPrecondition);
    }

    #[test]
    fn non_chat_kinds_are_refused() {
        for kind in [
            RequestKind::ToolCalling,
            RequestKind::AgentExecution,
            RequestKind::McpToolExecution,
            RequestKind::CodingAssistant,
        ] {
            let err = check_request_kind(kind as i32, false).unwrap_err();
            assert_eq!(
                err.code(),
                tonic::Code::FailedPrecondition,
                "kind {kind:?} must be refused"
            );
        }
        // Unknown numeric kinds are invalid, never implicitly plain chat.
        let err = check_request_kind(999, false).unwrap_err();
        assert_eq!(err.code(), tonic::Code::FailedPrecondition);
    }

    #[test]
    fn allow_non_chat_bypasses_gate() {
        assert!(check_request_kind(RequestKind::ToolCalling as i32, true).is_ok());
        assert!(check_request_kind(RequestKind::Unspecified as i32, true).is_ok());
        assert!(check_request_kind(999, true).is_ok());
    }

    #[test]
    fn meta_validation_rejects_missing_and_empty_request_id() {
        assert!(validate_meta(&None).is_err());
        assert!(validate_meta(&Some(RequestMeta {
            request_id: String::new()
        }))
        .is_err());
        assert!(validate_meta(&Some(RequestMeta {
            request_id: "   ".to_string()
        }))
        .is_err());
        assert!(validate_meta(&Some(RequestMeta {
            request_id: "req-1".to_string()
        }))
        .is_ok());
    }

    #[test]
    fn prepare_socket_path_tightens_owned_existing_dir_to_0700() {
        let dir = std::env::temp_dir().join(format!(
            "zroute-prepare-test-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .expect("system time must be after UNIX_EPOCH")
                .as_nanos()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).expect("failed to create temp dir");
        std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o755))
            .expect("failed to set temp dir to 0755");
        assert_eq!(
            std::fs::metadata(&dir).unwrap().mode() & 0o777,
            0o755,
            "precondition: temp dir must start at 0755"
        );

        let socket = dir.join("dataplane.sock");
        prepare_socket_path(&socket).expect("prepare_socket_path must succeed");

        assert_eq!(
            std::fs::metadata(&dir).unwrap().mode() & 0o777,
            0o700,
            "owned existing parent dir must be tightened to 0700"
        );
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn prepare_socket_path_rejects_unowned_permissive_dir() {
        // Policy-level: uid 0-owned, uid 1000 caller, /tmp-like 0o1777 mode.
        let err = validate_parent_dir_policy(0, 1000, 0o1777).unwrap_err();
        assert_eq!(err.kind(), std::io::ErrorKind::PermissionDenied);

        // Policy-level sanity for the accept/tighten branches.
        assert!(
            validate_parent_dir_policy(1000, 1000, 0o755).unwrap(),
            "owned non-0700 must tighten"
        );
        assert!(
            !validate_parent_dir_policy(1000, 1000, 0o700).unwrap(),
            "owned 0700 must be left alone"
        );
        assert!(
            !validate_parent_dir_policy(0, 1000, 0o700).unwrap(),
            "unowned without group/other bits must be accepted as-is"
        );

        // End-to-end (non-root only): /tmp is root-owned and world-writable,
        // so using it directly as the socket parent must be refused.
        // Skipped when running as root, where /tmp would be "owned".
        if current_euid().expect("current_euid must succeed") != 0 {
            let err = prepare_socket_path(Path::new("/tmp/zroute-unowned-test.sock"))
                .expect_err("/tmp as socket parent must be rejected for non-root");
            assert_eq!(err.kind(), std::io::ErrorKind::PermissionDenied);
        }
    }
}
