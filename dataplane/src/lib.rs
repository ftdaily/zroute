pub mod cache;
pub mod compression;
pub mod grpc;
pub mod tokenizer;

/// Generated bindings for `zroute.dataplane.v1` from
/// `../contracts/proto/dataplane.proto` (compiled in place by `build.rs`).
pub mod pb {
    tonic::include_proto!("zroute.dataplane.v1");
}
