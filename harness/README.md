# ZRoute Golden Replay Harness (Local Phase 0)

## Purpose
Black-box local verification harness for ZRoute Phase 0 (before Phase 2 Go gateway implementation begins).
- Uses **local sanitized fixtures** modeled on `OmniRoute/` schemas.
- **No VPS access**, **no production credentials**, **no live upstream calls** (all upstream traffic is replayed by `mock_upstream.py` on `127.0.0.1:0`).
- **Internal Release-Gate Policy (ADR-011, ADR-012):** Vendor benchmarks (including Dasein Labs) are external references only. ZRoute promotion and profile changes (`OFF` -> `Adaptive Safe` -> `Balanced`) are gated exclusively on this internal reproducible replay & per-engine ON/OFF measurement (token delta, latency, passthrough status).

## Sanitization Rules
- Raw or unsanitized captures MUST NEVER be committed; `/harness/fixtures/raw/` and `*.raw.json` are gitignored.
- All fixtures under `harness/fixtures/sanitized/` use synthetic tokens (`sk-zroute-test-[REDACTED]`, `cr_test_[REDACTED]`) and `.test` domains.

## Running
```sh
./ZRoute/harness/run.sh
# or
python3 ZRoute/harness/replay.py --json
```
Exit code `0` means all golden cases and policy invariants passed.
