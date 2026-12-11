# Handoff: Phase 6.7 Track A+B (Rust) — `prepare_socket_path` Hardening & Release Profile (`w2:p3F`)

Working directory: `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
Language: **English only** for all new code, comments, and tests.

## Hard Constraints
- `contracts/**`, `db/**`, and `gateway/**` are **READ-ONLY** for this handoff.
- Keep `dataplane/Cargo.toml` allowlist strictly intact (zero new crates, zero `unsafe`).

## Deliverables

### 1. Harden `prepare_socket_path` in `dataplane/src/grpc/mod.rs`
- Add stdlib-only helper `current_euid() -> std::io::Result<u32>` reading `std::fs::metadata("/proc/self")?.uid()` (using `std::os::unix::fs::MetadataExt`).
- Add helper `validate_parent_dir_policy(owner_uid: u32, my_uid: u32, mode: u32) -> std::io::Result<bool>`:
  - If `owner_uid == my_uid`: return `Ok((mode & 0o777) != 0o700)` (`true` means tighten to `0o700`).
  - If `owner_uid != my_uid`:
    - If `(mode & 0o077) != 0`: return `Err(std::io::Error::new(std::io::ErrorKind::PermissionDenied, "socket parent directory is not owned by current user and has permissive mode"))`.
    - Otherwise return `Ok(false)`.
- Update `prepare_socket_path(socket: &Path)` (`dataplane/src/grpc/mod.rs:104-121`):
  - If `parent` does not exist: `std::fs::create_dir_all(parent)?` and `std::fs::set_permissions(parent, Permissions::from_mode(0o700))?`.
  - If `parent` already exists: inspect `std::fs::metadata(parent)?` (`uid()`, `mode()`), call `validate_parent_dir_policy(meta.uid(), current_euid()?, meta.mode())?`, and ONLY if it returns `Ok(true)`, call `std::fs::set_permissions(parent, Permissions::from_mode(0o700))?`.
- Add named unit tests in `dataplane/src/grpc/mod.rs`:
  - `prepare_socket_path_tightens_owned_existing_dir_to_0700`: create a `0o755` temp dir owned by current user, call `prepare_socket_path`, assert parent dir mode becomes `0o700`.
  - `prepare_socket_path_rejects_unowned_permissive_dir`: test `validate_parent_dir_policy(0, 1000, 0o1777)` returns `PermissionDenied`, and if `current_euid()? != 0`, test `prepare_socket_path(Path::new("/tmp/zroute-unowned-test.sock"))` returns `PermissionDenied`.

### 2. Reproducible Release Profile in `dataplane/Cargo.toml`
- Add `[profile.release]` to `dataplane/Cargo.toml`:
  ```toml
  [profile.release]
  codegen-units = 1
  debug = 0
  strip = "symbols"
  incremental = false
  ```

## Verification
Run:
`cd dataplane && RUSTFLAGS="-C target-cpu=x86-64-v2" cargo test && cargo clippy --all-targets -- -D warnings`
Report exact test results and clippy output.
