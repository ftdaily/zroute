# AGY (`w2:p3Y`) Phase 3 Final Wiring Handoff — `executor.go` & `main.go`

## Strict Ownership & Guardrails
- **Edit ONLY:**
  1. `ZRoute/gateway/internal/executor/executor.go`
  2. `ZRoute/gateway/cmd/zroute/main.go`
  3. `ZRoute/gateway/internal/executor/e2e_dataplane_test.go` (new E2E test)
- **FORBIDDEN:** Do NOT edit `contracts/**`, `db/migrations/**`, `dataplane/**`, `go.mod`, or any other package. Zero new dependencies, zero `trim2`, zero live provider calls, zero hardcoded CC versions/UA/CCH.
- **Language:** All code comments & docstrings in **English**.
- **Reference files to read first:**
  - `ZRoute/gateway/internal/executor/executor.go`
  - `ZRoute/gateway/internal/executor/executor_test.go`
  - `ZRoute/gateway/internal/compression/dispatcher.go`
  - `ZRoute/gateway/internal/dataplane/client.go`
  - `ZRoute/gateway/internal/recovery/store.go`
  - `ZRoute/gateway/cmd/zroute/main.go`

---

## Required Changes

### 1. `ZRoute/gateway/internal/executor/executor.go`
1. Add fields to `Executor`:
   - `Compression *compression.Dispatcher`
   - `DefaultCompressionEngine string` (defaults to `"off"` when empty)
2. Add fields to `Observation`:
   - `CompressionOutcome string`
   - `CacheStatus string`
3. Replace the stub at line 237 (`compression.Dispatcher{}.Compress(r.Context(), "off", payload).Body`):
   - Resolve `engine`: check `strings.TrimSpace(r.Header.Get("X-ZRoute-Compression-Engine"))`; if empty, use `e.DefaultCompressionEngine`; if still empty, `"off"`.
   - Keep `obs.Request` as the immutable pre-compression snapshot (`obs.Request` is already set before the loop; do NOT overwrite `obs.Request` with compressed `payload`).
   - If `e.Compression != nil`:
     - Call `res := e.Compression.Apply(r.Context(), compression.Request{Engine: engine, Body: payload, Tenant: key.ID, Session: session})`
     - Set `payload = res.Body` and `obs.CompressionOutcome = res.Outcome`
   - Else:
     - Set `obs.CompressionOutcome = "SKIPPED_POLICY"`
   - Set `obs.CacheStatus = "bypass"` (when not served from cache).

### 2. `ZRoute/gateway/cmd/zroute/main.go`
1. In `health()`: when `cfg.DataplaneSocket != ""`, probe `dp.Handshake(c, &dataplanev1.HandshakeRequest{Meta: &dataplanev1.RequestMeta{RequestId: httpx.ID()}})` and verify `resp.ContractMajor == 1` (instead of hardcoded `false`).
2. Wire `Compression: &compression.Dispatcher{Dataplane: dp}` into `exec := &executor.Executor{...}` (keep `Recovery` `nil` when no persistent recovery store is configured, so lossy engines like `rtk` safely skip per `ADR-018`).
3. In `exec.Observe`: set `record.CacheStatus` from `o.CacheStatus` (default `"bypass"`) and `record.CompressionOutcome` from `o.CompressionOutcome` (default `"SKIPPED_POLICY"`).

### 3. `ZRoute/gateway/internal/executor/e2e_dataplane_test.go`
Write an end-to-end test `TestE2EDataplaneWiring` (auto-locating `../../../dataplane/target/release/zroute-dataplane` and starting it on a temp UDS `0600` socket, or skipping cleanly only if the binary does not exist — note it DOES exist at that path) + `httptest.NewServer` mock upstream:
1. **`headroom` applied end-to-end:** `POST /v1/chat/completions` with `X-ZRoute-Compression-Engine: headroom` on a payload containing `system` prompt, `tools`, `tool_calls` arguments, and an 8-row homogeneous JSON `tool` message -> upstream receives compacted TOON body, `obs.CompressionOutcome == "APPLIED"`, `system`/`tools`/`tool_calls` unchanged, `obs.Request` still holds the original uncompressed snapshot.
2. **ADR-018 recovery gate for `rtk`:**
   - Without `Recovery`: `X-ZRoute-Compression-Engine: rtk` -> `obs.CompressionOutcome == "SKIPPED_POLICY"`, upstream receives original body.
   - With `Recovery` (`&recovery.Store{Artifacts: recovery.NewMemoryArtifacts(), State: recovery.NewMemoryState(), TTL: time.Minute}`): `rtk` -> `obs.CompressionOutcome == "APPLIED"`, `Compiling ...` stripped, `FAIL ...` error line preserved.
3. **ADR-016 fail-open when dataplane socket is down:** `dataplane.New("/tmp/nonexistent-zroute.sock", ...)` -> `obs.CompressionOutcome == "PASSTHROUGH_ERROR"`, upstream still receives original body and client gets `200 OK`.

---

## Verification Before Replying
Run from `ZRoute/gateway/`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test -v ./internal/executor -run TestE2EDataplaneWiring
go test ./...
```
All commands must exit `0`. Reply `DONE` with the exact list of files modified and test output.
