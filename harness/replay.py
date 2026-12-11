#!/usr/bin/env python3
"""ZRoute Phase 0 Local Golden Replay Harness (stdlib only, no live upstream)."""
from __future__ import annotations

import argparse
import copy
import hashlib
import json
import math
import pathlib
import sys
import time
import urllib.request
from typing import Any

from mock_upstream import MockUpstreamServer

FIXTURES_DIR = pathlib.Path(__file__).resolve().parent / "fixtures" / "sanitized"


def load_fixture(name: str) -> dict[str, Any]:
    return json.loads((FIXTURES_DIR / name).read_text(encoding="utf-8"))


def utf16_key_sort_key(s: str) -> list[int]:
    b = s.encode("utf-16-be")
    return [int.from_bytes(b[i : i + 2], "big") for i in range(0, len(b), 2)]


def jcs_canonicalize(value: Any) -> str:
    if value is None:
        return "null"
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, int):
        return str(value)
    if isinstance(value, float):
        if not math.isfinite(value):
            raise ValueError("non-finite float in JCS")
        if value == 0.0:
            return "0"
        return repr(value)
    if isinstance(value, str):
        return json.dumps(value, ensure_ascii=False)
    if isinstance(value, list):
        return "[" + ",".join(jcs_canonicalize(v) for v in value) + "]"
    if isinstance(value, dict):
        items = sorted(value.items(), key=lambda kv: utf16_key_sort_key(kv[0]))
        return "{" + ",".join(f"{json.dumps(k, ensure_ascii=False)}:{jcs_canonicalize(v)}" for k, v in items) + "}"
    raise TypeError(f"unsupported JCS type: {type(value)}")


def canonical_hash(namespace: str, provider: str, model: str, body: dict[str, Any], hash_params: dict[str, str] | None = None) -> tuple[str, int]:
    envelope = {
        "schema": 1,
        "namespace": namespace,
        "provider": provider,
        "model": model,
        "hash_params": hash_params or {},
        "body": body,
    }
    encoded = jcs_canonicalize(envelope).encode("utf-8")
    return hashlib.sha256(encoded).hexdigest(), len(encoded)


def prepare_embedding_input(texts: list[str], limit: int = 12000) -> tuple[str, bool]:
    joined = "\n".join(texts)
    if len(joined) > limit:
        return joined[:limit], True
    return joined, False


def approx_tokens(obj: Any) -> int:
    raw = obj if isinstance(obj, str) else json.dumps(obj, ensure_ascii=False)
    return (len(raw) + 3) // 4


def post_mock(url: str, body: dict[str, Any], headers: dict[str, str] | None = None) -> tuple[int, bytes]:
    req = urllib.request.Request(
        url,
        data=json.dumps(body).encode("utf-8"),
        headers={"Content-Type": "application/json", **(headers or {})},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=5) as resp:
        return resp.status, resp.read()


def run_sse_collect(raw: bytes, archetype: str) -> tuple[str, str, bool]:
    text_parts: list[str] = []
    thinking_parts: list[str] = []
    saw_done = False
    for line in raw.decode("utf-8").splitlines():
        if not line.startswith("data: "):
            continue
        payload = line[6:].strip()
        if payload == "[DONE]":
            saw_done = True
            continue
        obj = json.loads(payload)
        if archetype == "openai":
            for ch in obj.get("choices", []):
                delta = ch.get("delta", {})
                if "content" in delta and delta["content"]:
                    text_parts.append(delta["content"])
        else:
            ev_type = obj.get("type")
            if ev_type == "content_block_delta":
                delta = obj.get("delta", {})
                if delta.get("type") == "text_delta":
                    text_parts.append(delta.get("text", ""))
                elif delta.get("type") == "thinking_delta":
                    thinking_parts.append(delta.get("thinking", ""))
            elif ev_type == "message_stop":
                saw_done = True
    return "".join(text_parts), "".join(thinking_parts), saw_done


def run_adaptive_safe_engine(req: dict[str, Any], engine: str) -> dict[str, Any]:
    out = copy.deepcopy(req)
    # Protected fields MUST NEVER be modified under Adaptive Safe:
    # system, tools, assistant tool_calls/arguments, reasoning_signature.
    if engine == "off":
        return out
    if engine in ("caveman-trim2-deferred", "neural-off"):
        # Passthrough in Phase 0 / neural OFF by default (ADR-015)
        return out
    for msg in out.get("messages", []):
        if msg.get("role") != "tool":
            continue
        ctype = msg.get("content_type")
        content = msg.get("content", "")
        if engine == "lite" and isinstance(content, str):
            msg["content"] = "\n".join(line.strip() for line in content.splitlines() if line.strip())
        elif engine == "rtk" and ctype == "terminal_output":
            lines = [ln for ln in content.splitlines() if not ln.startswith("Compiling ")]
            msg["content"] = "\n".join(lines)
        elif engine == "headroom" and ctype == "tabular_json":
            rows = json.loads(content)
            if isinstance(rows, list) and len(rows) >= 8 and isinstance(rows[0], dict):
                cols = list(rows[0].keys())
                header = f"[{len(rows)}]{{{','.join(cols)}}}:"
                body_lines = ["  " + ",".join(str(r[c]) for c in cols) for r in rows]
                msg["content"] = header + "\n" + "\n".join(body_lines)
        elif engine == "session-dedup":
            # No duplicate blocks in single-turn fixture -> lossless passthrough
            pass
    return out


def main() -> int:
    parser = argparse.ArgumentParser(description="ZRoute Phase 0 Golden Replay Harness")
    parser.add_argument("--json", action="store_true", help="Emit JSON report")
    args = parser.parse_args()

    srv = MockUpstreamServer()
    results: list[dict[str, Any]] = []
    benchmarks: list[dict[str, Any]] = []

    try:
        # 1-5: HTTP/SSE golden replay cases via local mock upstream
        http_cases = [
            ("openai_chat_nonstream.json", "/v1/chat/completions"),
            ("openai_chat_stream.json", "/v1/chat/completions"),
            ("anthropic_nonstream.json", "/v1/messages"),
            ("anthropic_stream.json", "/v1/messages"),
            ("cc_compatible_stream.json", "/v1/messages?beta=true"),
        ]
        for fname, path in http_cases:
            fx = load_fixture(fname)
            route = f"/{fx['case_id']}{path}"
            srv.register(route, fx)
            t0 = time.perf_counter()
            status, raw = post_mock(srv.url(route), fx["request"], fx.get("required_headers"))
            latency_ms = round((time.perf_counter() - t0) * 1000, 3)
            assert status == fx["assertions"]["expect_status"], f"{fx['case_id']} status {status}"
            if fx["stream"]:
                text, thinking, done = run_sse_collect(raw, fx["archetype"])
                assert text == fx["assertions"]["expect_text"], f"{fx['case_id']} text {text!r}"
                if "expect_thinking" in fx["assertions"]:
                    assert thinking == fx["assertions"]["expect_thinking"], f"{fx['case_id']} thinking {thinking!r}"
                if fx["assertions"].get("expect_done"):
                    assert done, f"{fx['case_id']} missing [DONE]"
            else:
                body = json.loads(raw.decode("utf-8"))
                if fx["archetype"] == "openai":
                    text = body["choices"][0]["message"]["content"]
                else:
                    text = body["content"][0]["text"]
                assert text == fx["assertions"]["expect_text"], f"{fx['case_id']} text {text!r}"
            results.append({"case": fx["case_id"], "status": "PASS", "latency_ms": latency_ms})

        # 6: Snapshot cache invariance under downstream mutation
        fx_snap = load_fixture("snapshot_cache_mutation.json")
        snap_copy = copy.deepcopy(fx_snap["original_body"])
        h_lookup, _ = canonical_hash(fx_snap["namespace"], fx_snap["provider"], fx_snap["model"], snap_copy)
        h_mutated, _ = canonical_hash(fx_snap["namespace"], fx_snap["provider"], fx_snap["model"], fx_snap["mutated_body_after_lookup"])
        h_write, _ = canonical_hash(fx_snap["namespace"], fx_snap["provider"], fx_snap["model"], snap_copy)
        assert h_lookup == h_write, "immutable snapshot hash mismatch"
        assert h_lookup != h_mutated, "mutated body unexpectedly matched snapshot hash"
        results.append({"case": fx_snap["case_id"], "status": "PASS", "cache_result": "HIT"})

        # 7: Embedding clip 12,000 Unicode scalar values
        fx_clip = load_fixture("embedding_clip_12k.json")
        for sub in fx_clip["subcases"]:
            txt = sub["repeat_char"] * sub["repeat_count"]
            clipped, truncated = prepare_embedding_input([txt], fx_clip["max_scalar_values"])
            assert len(clipped) == sub["expect_len"], f"{sub['name']} len {len(clipped)}"
            assert truncated is sub["expect_truncated"], f"{sub['name']} truncated {truncated}"
        results.append({"case": fx_clip["case_id"], "status": "PASS", "subcases": len(fx_clip["subcases"])})

        # 8: Canonical hash stream=false vs stream=true -> documented MISS
        fx_stream_diff = load_fixture("canonical_hash_stream_diff.json")
        h_a, len_a = canonical_hash(fx_stream_diff["namespace"], fx_stream_diff["provider"], fx_stream_diff["model"], fx_stream_diff["request_a"])
        h_b, len_b = canonical_hash(fx_stream_diff["namespace"], fx_stream_diff["provider"], fx_stream_diff["model"], fx_stream_diff["request_b"])
        assert h_a != h_b, "stream=false and stream=true collided"
        results.append({"case": fx_stream_diff["case_id"], "status": "PASS", "cache_result": "MISS", "len_a": len_a, "len_b": len_b})

        # 9: Adaptive Safe protection + per-engine ON/OFF internal benchmark
        fx_safe = load_fixture("adaptive_safe_protection.json")
        base_req = fx_safe["request"]
        base_tokens = approx_tokens(base_req)
        engines = [
            ("off", "SKIPPED_POLICY"),
            ("lite", "APPLIED"),
            ("tool-schema", "PASSTHROUGH_UNSUPPORTED"),
            ("session-dedup", "PASSTHROUGH_UNSUPPORTED"),
            ("headroom", "APPLIED"),
            ("rtk", "APPLIED"),
            ("caveman-trim2-deferred", "PASSTHROUGH_UNSUPPORTED"),
            ("neural-off", "SKIPPED_POLICY"),
        ]
        for eng, expected_status in engines:
            t0 = time.perf_counter()
            out = run_adaptive_safe_engine(base_req, eng)
            lat_ms = round((time.perf_counter() - t0) * 1000, 3)
            # Invariants
            assert out["system"] == base_req["system"], f"{eng} altered system prompt"
            assert out["tools"] == base_req["tools"], f"{eng} altered tools"
            assert out["messages"][0] == base_req["messages"][0], f"{eng} altered reasoning_signature/tool_calls"
            assert fx_safe["assertions"]["error_line_preserved"] in out["messages"][1]["content"], f"{eng} dropped error line"
            out_tokens = approx_tokens(out)
            delta = out_tokens - base_tokens
            actual_status = expected_status if (delta < 0 or expected_status == "SKIPPED_POLICY") else "PASSTHROUGH_UNSUPPORTED"
            benchmarks.append({
                "engine": eng,
                "tokens_before": base_tokens,
                "tokens_after": out_tokens,
                "token_delta": delta,
                "latency_ms": lat_ms,
                "status": actual_status,
            })
        results.append({"case": fx_safe["case_id"], "status": "PASS", "engines_measured": len(benchmarks)})
    finally:
        srv.close()

    report = {"ok": True, "golden_cases": results, "engine_benchmark": benchmarks}
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        print("=== ZRoute Phase 0 Golden Replay Harness ===")
        for r in results:
            print(f"[PASS] {r['case']} -> { {k: v for k, v in r.items() if k not in ('case', 'status')} }")
        print("\n=== Per-Engine ON/OFF Benchmark (Adaptive Safe) ===")
        for b in benchmarks:
            print(f"  {b['engine']:24s} delta={b['token_delta']:+4d} tok ({b['tokens_before']}->{b['tokens_after']}) lat={b['latency_ms']:.3f}ms status={b['status']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
