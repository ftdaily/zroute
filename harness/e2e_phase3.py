#!/usr/bin/env python3
"""Phase 3 E2E wiring & per-engine benchmark against live Rust UDS dataplane."""
from __future__ import annotations

import json
import os
import pathlib
import shutil
import stat
import subprocess
import sys
import tempfile
import time

ZROUTE_ROOT = pathlib.Path(__file__).resolve().parent.parent
DATAPLANE_BIN = ZROUTE_ROOT / "dataplane" / "target" / "release" / "zroute-dataplane"
GATEWAY_DIR = ZROUTE_ROOT / "gateway"
FIXTURE_PATH = ZROUTE_ROOT / "harness" / "fixtures" / "sanitized" / "adaptive_safe_protection.json"


def wait_for_socket(sock_path: pathlib.Path, timeout_s: float = 5.0) -> None:
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        if sock_path.exists():
            return
        time.sleep(0.05)
    raise RuntimeError(f"dataplane socket did not appear at {sock_path}")


def main() -> int:
    if not DATAPLANE_BIN.exists():
        raise FileNotFoundError(f"missing release binary: {DATAPLANE_BIN}")

    tmp_dir = pathlib.Path(tempfile.mkdtemp(prefix="zroute-p3-"))
    sock_path = tmp_dir / "dataplane.sock"
    bench_bin = tmp_dir / "zroute-bench"
    dp_proc = None

    try:
        build_env = os.environ.copy()
        build_env.update({"CGO_ENABLED": "0", "GOAMD64": "v2", "GOOS": "linux", "GOARCH": "amd64"})
        subprocess.run(
            ["go", "build", "-o", str(bench_bin), "./cmd/zroute-bench"],
            cwd=str(GATEWAY_DIR),
            env=build_env,
            check=True,
        )

        dp_env = os.environ.copy()
        dp_env["ZROUTE_DATAPLANE_SOCKET"] = str(sock_path)
        dp_proc = subprocess.Popen(
            [str(DATAPLANE_BIN)],
            env=dp_env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        wait_for_socket(sock_path)
        mode = stat.S_IMODE(sock_path.stat().st_mode)
        assert mode == 0o600, f"expected socket mode 0600, got {oct(mode)}"

        out = subprocess.check_output(
            [str(bench_bin), "--socket", str(sock_path), "--fixture", str(FIXTURE_PATH)],
            text=True,
        )
        rows = json.loads(out)
        print("\n=== Phase 3 Live Rust UDS + Go Dispatcher Benchmark (Real Rust Tokenizer) ===")
        for r in rows:
            print(
                f"  {r['engine']:16s} tokens={r['tokens_before']}->{r['tokens_after']} "
                f"delta={-r['token_delta']:+4d} lat={r['latency_ms']:6.3f}ms outcome={r['outcome']}"
            )
        by_engine = {r["engine"]: r for r in rows}

        assert by_engine["off"]["outcome"] == "SKIPPED_POLICY" and by_engine["off"]["token_delta"] == 0
        assert by_engine["tool-schema"]["outcome"] == "SKIPPED_POLICY" and by_engine["tool-schema"]["token_delta"] == 0
        assert by_engine["headroom"]["outcome"] == "APPLIED" and by_engine["headroom"]["token_delta"] > 0
        assert by_engine["rtk"]["outcome"] == "APPLIED" and by_engine["rtk"]["token_delta"] > 0
        assert by_engine["caveman@adaptive_safe"]["outcome"] == "SKIPPED_POLICY" and by_engine["caveman@adaptive_safe"]["token_delta"] == 0
        assert by_engine["caveman@balanced"]["outcome"] in ("SKIPPED_POLICY", "APPLIED")
        assert by_engine["caveman@balanced"]["token_delta"] >= 0

        print("\n=== Phase 3 Live Rust UDS + Go Dispatcher Benchmark (Real Rust Tokenizer) ===")
        for r in rows:
            print(
                f"  {r['engine']:16s} tokens={r['tokens_before']}->{r['tokens_after']} "
                f"delta={-r['token_delta']:+4d} lat={r['latency_ms']:6.3f}ms outcome={r['outcome']}"
            )
        print(f"[PASS] UDS socket mode=0600 verified at {sock_path}")
        return 0
    finally:
        if dp_proc is not None:
            dp_proc.terminate()
            try:
                dp_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                dp_proc.kill()
        shutil.rmtree(tmp_dir, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
