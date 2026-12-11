fn main() {
    tonic_prost_build::configure()
        .build_server(true)
        .build_client(true)
        .compile_protos(
            &["../contracts/proto/dataplane.proto"],
            &["../contracts/proto"],
        )
        .expect("failed to compile ../contracts/proto/dataplane.proto");
    println!("cargo:rerun-if-changed=../contracts/proto/dataplane.proto");
}
