#!/usr/bin/env bash
# Machine verification script for the ZRoute local full stack.
# Outputs explicit [PASS] / [FAIL] per check.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="$ROOT_DIR/deploy/.env.dev"
if [ ! -f "$ENV_FILE" ]; then
  echo "[FAIL] Missing $ENV_FILE — run ./scripts/local-setup.sh first" >&2
  exit 1
fi

set -a
# shellcheck disable=SC1090
source "$ENV_FILE"
set +a

BASE_URL="http://127.0.0.1:${ZROUTE_PORT:-20128}"
UI_URL="http://127.0.0.1:${ZROUTE_UI_PORT:-3000}"
ADMIN_TOKEN="${ZROUTE_ADMIN_TOKEN:?ZROUTE_ADMIN_TOKEN required}"

python3 - "$ROOT_DIR" "$BASE_URL" "$UI_URL" "$ADMIN_TOKEN" <<'PY'
import json
import os
import subprocess
import sys
import threading
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, HTTPServer

root_dir, base_url, ui_url, admin_token = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]

def http_json(method, url, body=None, headers=None):
    hdrs = dict(headers or {})
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=10) as resp:
        return resp.status, dict(resp.headers), resp.read()

# 1) /api/health
status, _, raw = http_json("GET", f"{base_url}/api/health")
health = json.loads(raw)
assert status == 200 and health.get("status") == "ok", f"health unexpected: {status} {raw}"
print(f"[PASS] 1. GET /api/health -> 200 status={health['status']}")

# 2) MCP tools/list == 44 (create key with contract scopes so fail-closed scope filter is exercised)
with open(os.path.join(root_dir, "contracts/mcp/tools.json"), "r", encoding="utf-8") as f:
    contract_tools = json.load(f)["tools"]
all_scopes = sorted({sc for t in contract_tools for sc in t.get("scopes", [])})

admin_hdr = {"Authorization": f"Bearer {admin_token}"}
status, _, raw = http_json("POST", f"{base_url}/api/keys", {"name": "local-verify-key", "scopes": all_scopes}, admin_hdr)
key_resp = json.loads(raw)
api_key = key_resp["secret"]
key_id = key_resp["key"]["id"]
inf_hdr = {"Authorization": f"Bearer {api_key}"}

mcp_hdr = {
    "Authorization": f"Bearer {api_key}",
    "Accept": "application/json, text/event-stream",
    "Content-Type": "application/json",
}
_, resp_hdrs, _ = http_json(
    "POST",
    f"{base_url}/api/mcp/stream",
    {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "initialize",
        "params": {
            "protocolVersion": "2025-03-26",
            "capabilities": {},
            "clientInfo": {"name": "local-verify", "version": "1.0"},
        },
    },
    mcp_hdr,
)
mcp_sid = resp_hdrs.get("Mcp-Session-Id") or resp_hdrs.get("mcp-session-id")
assert mcp_sid, f"missing Mcp-Session-Id header: {resp_hdrs}"

http_json(
    "POST",
    f"{base_url}/api/mcp/stream",
    {"jsonrpc": "2.0", "method": "notifications/initialized"},
    {**mcp_hdr, "Mcp-Session-Id": mcp_sid},
)
_, _, raw = http_json(
    "POST",
    f"{base_url}/api/mcp/stream",
    {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}},
    {**mcp_hdr, "Mcp-Session-Id": mcp_sid},
)
text = raw.decode("utf-8")
if "data: " in text:
    for line in text.splitlines():
        if line.startswith("data: "):
            text = line[6:]
            break
tools = json.loads(text)["result"]["tools"]
assert len(tools) == 44, f"expected 44 MCP tools, got {len(tools)}"
print(f"[PASS] 2. MCP tools/list -> {len(tools)} KEEP tools")

# Start temporary mock upstream inside deploy_default Docker network (avoids host firewall drops).
mock_src = "/tmp/zroute_mock_upstream_src"
mock_bin = "/tmp/zroute-mock-upstream"
os.makedirs(mock_src, exist_ok=True)
with open(os.path.join(mock_src, "main.go"), "w", encoding="utf-8") as mf:
    mf.write('''package main
import ("encoding/json"; "io"; "net/http"; "os")
func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		model, _ := req["model"].(string)
		if model == "" { model = "gpt-4o" }
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl_mock_verify", "object": "chat.completion", "created": 1700000000, "model": model,
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "mock-ok"}, "finish_reason": "stop"}},
			"usage": map[string]any{"prompt_tokens": 12, "completion_tokens": 2, "total_tokens": 14},
		})
	})
	if err := http.ListenAndServe(":18080", nil); err != nil { os.Exit(1) }
}
''')
subprocess.run(["go", "build", "-o", mock_bin, os.path.join(mock_src, "main.go")], check=True, env={**os.environ, "CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "amd64"})
subprocess.run(["docker", "rm", "-f", "zroute-mock-upstream"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
subprocess.run(["docker", "run", "-d", "--rm", "--network", "deploy_default", "--name", "zroute-mock-upstream", "-v", f"{mock_bin}:/mock-upstream:ro", "postgres:16-alpine", "/mock-upstream"], check=True, stdout=subprocess.DEVNULL)

try:
    # Create temporary openai connection pointing at zroute-mock-upstream:18080
    _, _, raw = http_json(
        "POST",
        f"{base_url}/api/providers",
        {
            "providerId": "openai",
            "name": "local-mock-verify",
            "authType": "api_key",
            "credentials": {"apiKey": "sk-mock-placeholder"},
        },
        admin_hdr,
    )
    conn_id = json.loads(raw)["id"]
    subprocess.run(
        [
            "docker", "exec", "zroute-dev-postgres",
            "psql", "-U", os.environ.get("POSTGRES_USER", "zroute"), "-d", os.environ.get("POSTGRES_DB", "zroute"),
            "-c", f"UPDATE provider_connections SET base_url_override = 'http://zroute-mock-upstream:18080/v1' WHERE id = '{conn_id}';",
        ],
        check=True,
        stdout=subprocess.DEVNULL,
    )

    try:
        # 3) Chat fixture replay against mock upstream
        status, hdrs, raw = http_json(
            "POST",
            f"{base_url}/v1/chat/completions",
            {"model": "openai/gpt-4o", "messages": [{"role": "user", "content": "Reply with mock-ok."}]},
            inf_hdr,
        )
        chat = json.loads(raw)
        assert status == 200 and chat["choices"][0]["message"]["content"] == "mock-ok"
        print("[PASS] 3. Chat fixture replay -> 200 OK (mock-ok)")

        # 4) Caveman Adaptive Safe (SKIPPED_POLICY) vs Balanced (APPLIED + recovery ref)
        verbose_lines = [
            "CRITICAL: database connection pool exhausted on primary replica db-prod-01."
            if i == 40
            else f"2026-12-11T09:00:{i%60:02d}Z INFO worker-{i} heartbeat ok latency=2ms queue_depth=0 status=idle"
            for i in range(1, 81)
        ]
        payload = {
            "model": "openai/gpt-4o",
            "messages": [
                {"role": "user", "content": "\n".join(verbose_lines)},
                {"role": "user", "content": "Why did database connection pool fail on db-prod-01?"},
            ],
        }
        status, hdrs_safe, _ = http_json(
            "POST",
            f"{base_url}/v1/chat/completions",
            payload,
            {**inf_hdr, "X-ZRoute-Compression-Engine": "caveman", "X-ZRoute-Compression-Profile": "adaptive_safe", "X-ZRoute-Session-Id": key_id},
        )
        out_safe = hdrs_safe.get("X-Zroute-Compression-Outcome") or hdrs_safe.get("X-ZRoute-Compression-Outcome")
        assert status == 200 and out_safe == "SKIPPED_POLICY", f"expected SKIPPED_POLICY, got {out_safe}"

        status, hdrs_bal, _ = http_json(
            "POST",
            f"{base_url}/v1/chat/completions",
            payload,
            {**inf_hdr, "X-ZRoute-Compression-Engine": "caveman", "X-ZRoute-Compression-Profile": "balanced", "X-ZRoute-Session-Id": key_id},
        )
        out_bal = hdrs_bal.get("X-Zroute-Compression-Outcome") or hdrs_bal.get("X-ZRoute-Compression-Outcome")
        rec_ref = hdrs_bal.get("X-Zroute-Recovery-Ref") or hdrs_bal.get("X-ZRoute-Recovery-Ref")
        assert status == 200 and out_bal == "APPLIED" and rec_ref, f"expected APPLIED+ref, got {out_bal} ref={rec_ref}"
        print(f"[PASS] 4. Caveman Adaptive Safe={out_safe} vs Balanced={out_bal} (recovery_ref={rec_ref})")

        # 6) UI page / & /login + admin auth check via UI rewrite
        status, _, _ = http_json("GET", f"{ui_url}/")
        assert status == 200, f"UI / failed: {status}"
        status, _, _ = http_json("GET", f"{ui_url}/login")
        assert status == 200, f"UI /login failed: {status}"
        status, _, _ = http_json("GET", f"{ui_url}/api/keys", headers=admin_hdr)
        assert status == 200, f"UI /api/keys admin auth failed: {status}"
        print("[PASS] 6. UI / + /login + admin /api/keys -> 200 OK")

        # 7) UI Playground chat via Next.js rewrite (/v1/chat/completions)
        status, _, raw = http_json(
            "POST",
            f"{ui_url}/v1/chat/completions",
            {"model": "openai/gpt-4o", "messages": [{"role": "user", "content": "Reply with mock-ok."}]},
            inf_hdr,
        )
        ui_chat = json.loads(raw)
        assert status == 200 and ui_chat["choices"][0]["message"]["content"] == "mock-ok"
        print("[PASS] 7. UI Playground /v1/chat/completions -> 200 OK (mock-ok)")

        # 8) UI MCP tools/call via Next.js rewrite (/api/mcp/stream)
        status, _, raw = http_json(
            "POST",
            f"{ui_url}/api/mcp/stream",
            {"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "omniroute_compression_status", "arguments": {}}},
            {**mcp_hdr, "Mcp-Session-Id": mcp_sid},
        )
        assert status == 200
        mcp_text = raw.decode("utf-8")
        if "data: " in mcp_text:
            for line in mcp_text.splitlines():
                if line.startswith("data: "):
                    mcp_text = line[6:]
                    break
        mcp_res = json.loads(mcp_text)
        assert "result" in mcp_res and not mcp_res.get("error"), f"UI MCP tools/call failed: {mcp_res}"
        print("[PASS] 8. UI MCP tools/call (omniroute_compression_status) -> 200 OK")

        # 9) UI Logs page & call-logs API via UI rewrite
        status, _, _ = http_json("GET", f"{ui_url}/dashboard/logs")
        assert status == 200, f"UI /dashboard/logs failed: {status}"
        status, _, _ = http_json("GET", f"{ui_url}/api/usage/call-logs?source=hot&limit=10", headers=admin_hdr)
        assert status == 200, f"UI /api/usage/call-logs failed: {status}"
        print("[PASS] 9. UI /dashboard/logs + /api/usage/call-logs -> 200 OK")
    finally:
        http_json("DELETE", f"{base_url}/api/providers/{conn_id}", headers=admin_hdr)
finally:
    subprocess.run(["docker", "rm", "-f", "zroute-mock-upstream"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["rm", "-rf", mock_src, mock_bin], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    http_json("DELETE", f"{base_url}/api/keys/{key_id}", headers=admin_hdr)

# 5) Garage S3 archive round-trip test against local PG + Garage
env = dict(os.environ)
env["ZROUTE_TEST_POSTGRES_DSN"] = f"postgres://{env.get('POSTGRES_USER','zroute')}:{env.get('POSTGRES_PASSWORD','zroute-dev-placeholder')}@127.0.0.1:{env.get('POSTGRES_PORT','5432')}/{env.get('POSTGRES_DB','zroute')}?sslmode=disable"
env["ZROUTE_TEST_S3_ENDPOINT"] = f"http://127.0.0.1:{env.get('GARAGE_S3_PORT','3900')}"
env["ZROUTE_TEST_S3_REGION"] = env.get("ZROUTE_S3_REGION", "garage")
env["ZROUTE_TEST_S3_BUCKET"] = env.get("ZROUTE_S3_BUCKET", "zroute-archives")
env["ZROUTE_TEST_S3_ACCESS_KEY"] = env["ZROUTE_S3_ACCESS_KEY"]
env["ZROUTE_TEST_S3_SECRET_KEY"] = env["ZROUTE_S3_SECRET_KEY"]

res = subprocess.run(
    ["go", "test", "-count=1", "-run", "TestArchiveRoundtripPostgresAndGarage", "./internal/archive/..."],
    cwd=os.path.join(root_dir, "gateway"),
    env=env,
    capture_output=True,
    text=True,
)
assert res.returncode == 0, f"archive roundtrip failed:\n{res.stdout}\n{res.stderr}"
print("[PASS] 5. Garage S3 archive round-trip -> TestArchiveRoundtripPostgresAndGarage PASS")
PY
