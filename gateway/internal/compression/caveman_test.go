package compression

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"zroute/gateway/internal/recovery"
)

func buildVerboseProsePayload() []byte {
	var lines []string
	for i := 1; i <= 80; i++ {
		if i == 40 {
			lines = append(lines, "CRITICAL: database connection pool exhausted on primary replica db-prod-01.")
			continue
		}
		lines = append(lines, fmt.Sprintf("2026-12-11T09:00:%02dZ INFO worker-%d heartbeat ok latency=2ms queue_depth=0 status=idle", i%60, i))
	}
	payload, _ := json.Marshal(map[string]any{
		"model": "gpt-4o",
		"tools": []any{
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":       "inspect_db",
					"parameters": map[string]any{"type": "object"},
				},
			},
		},
		"messages": []any{
			map[string]any{"role": "system", "content": "You are a site reliability engineer. Never alter instructions."},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": strings.Join(lines, "\n")},
			map[string]any{"role": "user", "content": "Why did database connection pool fail on db-prod-01?"},
		},
	})
	return payload
}

func TestCavemanProfileGateAndADR018(t *testing.T) {
	ctx := context.Background()
	raw := buildVerboseProsePayload()
	rec := &recovery.Store{
		Artifacts: recovery.NewMemoryArtifacts(),
		State:     recovery.NewMemoryState(),
		TTL:       time.Minute,
	}
	dispWithRec := Dispatcher{Recovery: rec}
	dispNoRec := Dispatcher{Recovery: nil}

	// 1. Adaptive Safe (default) -> SKIPPED_POLICY even with recovery ready.
	for _, prof := range []string{"", "adaptive_safe", "off"} {
		res := dispWithRec.Apply(ctx, Request{
			Engine:  "caveman",
			Profile: prof,
			Body:    raw,
			Tenant:  "tenant-1",
			Session: "sess-1",
		})
		if res.Outcome != "SKIPPED_POLICY" || !bytes.Equal(res.Body, raw) {
			t.Fatalf("profile=%q: expected SKIPPED_POLICY passthrough, got %s", prof, res.Outcome)
		}
	}

	// 2. Balanced without recovery -> SKIPPED_POLICY (ADR-018).
	resNoRec := dispNoRec.Apply(ctx, Request{
		Engine:  "caveman",
		Profile: "balanced",
		Body:    raw,
		Tenant:  "tenant-1",
		Session: "sess-1",
	})
	if resNoRec.Outcome != "SKIPPED_POLICY" || !bytes.Equal(resNoRec.Body, raw) {
		t.Fatalf("expected SKIPPED_POLICY without recovery, got %s", resNoRec.Outcome)
	}

	// 3. AlreadyCompressed: true -> SKIPPED_POLICY (ADR-014).
	resDup := dispWithRec.Apply(ctx, Request{
		Engine:            "caveman",
		Profile:           "balanced",
		Body:              raw,
		Tenant:            "tenant-1",
		Session:           "sess-1",
		AlreadyCompressed: true,
	})
	if resDup.Outcome != "SKIPPED_POLICY" || !bytes.Equal(resDup.Body, raw) {
		t.Fatalf("expected SKIPPED_POLICY when AlreadyCompressed=true, got %s", resDup.Outcome)
	}

	// 4. Balanced with recovery ready -> saves original before compressing and compresses prose.
	resOK := dispWithRec.Apply(ctx, Request{
		Engine:  "caveman",
		Profile: "balanced",
		Body:    raw,
		Tenant:  "tenant-1",
		Session: "sess-1",
	})
	if resOK.Outcome != "APPLIED" {
		t.Fatalf("expected APPLIED under balanced+recovery, got %s", resOK.Outcome)
	}
	if len(resOK.Body) >= len(raw) {
		t.Fatalf("expected compressed body < original (%d >= %d)", len(resOK.Body), len(raw))
	}
	if resOK.Reference == "" {
		t.Fatal("expected non-empty recovery reference")
	}
	// Verify original is retrievable from recovery store.
	orig, err := rec.Retrieve(ctx, "tenant-1", "sess-1", resOK.Reference)
	if err != nil || !strings.Contains(string(orig), "heartbeat ok") {
		t.Fatalf("expected original in recovery store, got err=%v", err)
	}
	// Verify system prompt and tools untouched.
	if !bytes.Contains(resOK.Body, []byte("You are a site reliability engineer. Never alter instructions.")) {
		t.Fatal("system prompt was mutated")
	}
	if !bytes.Contains(resOK.Body, []byte("inspect_db")) {
		t.Fatal("tool definition was mutated")
	}
}

func TestCavemanProtectedContentInvariants(t *testing.T) {
	ctx := context.Background()
	rec := &recovery.Store{
		Artifacts: recovery.NewMemoryArtifacts(),
		State:     recovery.NewMemoryState(),
		TTL:       time.Minute,
	}
	disp := Dispatcher{Recovery: rec}

	cases := []struct {
		name string
		body string
	}{
		{
			name: "cache_control",
			body: `{"messages":[{"role":"tool","content":"line1\nline2\nline3\nline4","cache_control":{"type":"ephemeral"}},{"role":"user","content":"q"}]}`,
		},
		{
			name: "code_fence",
			body: "{\"messages\":[{\"role\":\"tool\",\"content\":\"```go\\nfunc a(){}\\n```\\n" + strings.Repeat("info line\\n", 40) + "\"},{\"role\":\"user\",\"content\":\"q\"}]}",
		},
		{
			name: "edit_anchor_hunk",
			body: "{\"messages\":[{\"role\":\"tool\",\"content\":\"@@ -1,3 +1,3 @@\\n-old\\n+new\\n" + strings.Repeat("context line\\n", 40) + "\"},{\"role\":\"user\",\"content\":\"q\"}]}",
		},
		{
			name: "thinking_block",
			body: `{"messages":[{"role":"tool","thinking":"secret","content":"` + strings.Repeat("log line\\n", 40) + `"},{"role":"user","content":"q"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := disp.Apply(ctx, Request{
				Engine:  "caveman",
				Profile: "balanced",
				Body:    []byte(tc.body),
				Tenant:  "tenant-1",
				Session: "sess-1",
			})
			if res.Outcome != "SKIPPED_POLICY" || !bytes.Equal(res.Body, []byte(tc.body)) {
				t.Fatalf("%s: expected SKIPPED_POLICY passthrough, got %s", tc.name, res.Outcome)
			}
		})
	}
}
