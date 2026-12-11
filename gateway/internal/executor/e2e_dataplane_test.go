package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/dataplane"
	dataplanev1 "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/recovery"
	"zroute/gateway/internal/registry"
)

func TestE2EDataplaneWiring(t *testing.T) {
	binPath := filepath.Clean("../../../dataplane/target/release/zroute-dataplane")
	if _, err := os.Stat(binPath); os.IsNotExist(err) {
		t.Skipf("zroute-dataplane binary not found at %s", binPath)
	} else if err != nil {
		t.Fatal(err)
	}

	sockPath := filepath.Join(t.TempDir(), "dataplane.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath)
	cmd.Env = append(os.Environ(), "ZROUTE_DATAPLANE_SOCKET="+sockPath)
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start zroute-dataplane: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})

	dp, err := dataplane.New(sockPath, 3, time.Second)
	if err != nil {
		t.Fatalf("dataplane.New failed: %v", err)
	}
	defer dp.Close()

	// Wait for the dataplane UDS server to accept handshakes.
	ready := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		hctx, hcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		resp, herr := dp.Handshake(hctx, &dataplanev1.HandshakeRequest{
			Meta: &dataplanev1.RequestMeta{RequestId: httpx.ID()},
		})
		hcancel()
		if herr == nil && resp.ContractMajor == 1 {
			ready = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !ready {
		t.Fatal("zroute-dataplane did not become ready in time")
	}

	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected socket mode 0600, got %#o", perm)
	}

	reg, err := registry.Load("../../../contracts/registry/providers")
	if err != nil {
		t.Fatal(err)
	}
	box, err := connections.NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := json.Marshal(connections.Credentials{APIKey: "fake-provider-key"})
	connID := "11111111-1111-4111-8111-111111111112"
	enc, err := box.Encrypt(secret, connID)
	if err != nil {
		t.Fatal(err)
	}

	newExecutor := func(upstreamURL string, disp *compression.Dispatcher, observe func(Observation)) http.Handler {
		c := connections.Connection{
			ID:         connID,
			ProviderID: "openai",
			Status:     "active",
			AuthType:   "api_key",
			Encrypted:  enc,
			BaseURL:    upstreamURL,
		}
		ex := &Executor{
			Registry:    reg,
			Connections: connStore{[]connections.Connection{c}},
			Cipher:      box,
			Client:      NewClient(true),
			Compression: disp,
			Observe:     observe,
		}
		return auth.Service{Store: keyStore{}}.Middleware(ex)
	}

	mockUpstream := func(t *testing.T, gotBody *[]byte) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read upstream body: %v", err)
			}
			*gotBody = b
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`))
		}))
	}

	eightRows := `[` +
		`{"name":"pod-0","status":"Running","restarts":0,"node":"node-a"},` +
		`{"name":"pod-1","status":"Running","restarts":0,"node":"node-b"},` +
		`{"name":"pod-2","status":"Running","restarts":1,"node":"node-c"},` +
		`{"name":"pod-3","status":"Running","restarts":0,"node":"node-a"},` +
		`{"name":"pod-4","status":"Running","restarts":0,"node":"node-b"},` +
		`{"name":"pod-5","status":"Running","restarts":2,"node":"node-c"},` +
		`{"name":"pod-6","status":"Running","restarts":0,"node":"node-a"},` +
		`{"name":"pod-7","status":"Running","restarts":0,"node":"node-b"}` +
		`]`

	headroomPayload := map[string]any{
		"model": "gpt-4o",
		"tools": []any{
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        "list_pods",
					"description": "List kubernetes pods",
					"parameters": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"namespace": map[string]any{"type": "string"},
						},
					},
				},
			},
		},
		"messages": []any{
			map[string]any{"role": "system", "content": "You are a helpful infrastructure assistant."},
			map[string]any{"role": "user", "content": "List the pods in prod."},
			map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []any{
					map[string]any{
						"id":   "call_1",
						"type": "function",
						"function": map[string]any{
							"name":      "list_pods",
							"arguments": `{"namespace":"prod"}`,
						},
					},
				},
			},
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      eightRows,
			},
		},
	}

	t.Run("headroom_applied_end_to_end", func(t *testing.T) {
		var upstreamBody []byte
		up := mockUpstream(t, &upstreamBody)
		defer up.Close()

		var obs Observation
		h := newExecutor(up.URL, &compression.Dispatcher{Dataplane: dp}, func(o Observation) {
			obs = o
		})

		reqBytes, err := json.Marshal(headroomPayload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader(reqBytes))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		req.Header.Set("X-ZRoute-Compression-Engine", "headroom")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}
		if obs.CompressionOutcome != "APPLIED" {
			t.Fatalf("expected CompressionOutcome APPLIED, got %q", obs.CompressionOutcome)
		}
		if obs.CacheStatus != "bypass" {
			t.Fatalf("expected CacheStatus bypass, got %q", obs.CacheStatus)
		}
		if !bytes.Equal(obs.Request, reqBytes) {
			t.Fatal("obs.Request was mutated instead of holding original uncompressed snapshot")
		}

		var got struct {
			Tools    json.RawMessage   `json:"tools"`
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(upstreamBody, &got); err != nil {
			t.Fatalf("upstream body invalid JSON: %v", err)
		}
		origTools, _ := json.Marshal(headroomPayload["tools"])
		if !bytes.Equal(compactJSON(t, got.Tools), compactJSON(t, origTools)) {
			t.Fatalf("tools mutated: got %s, want %s", got.Tools, origTools)
		}
		if len(got.Messages) != 4 {
			t.Fatalf("expected 4 messages, got %d", len(got.Messages))
		}

		var sysMsg struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		_ = json.Unmarshal(got.Messages[0], &sysMsg)
		if sysMsg.Content != "You are a helpful infrastructure assistant." {
			t.Fatalf("system prompt mutated: %q", sysMsg.Content)
		}

		var asstMsg struct {
			ToolCalls []struct {
				Function struct {
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		}
		_ = json.Unmarshal(got.Messages[2], &asstMsg)
		if len(asstMsg.ToolCalls) != 1 || asstMsg.ToolCalls[0].Function.Arguments != `{"namespace":"prod"}` {
			t.Fatalf("tool_calls arguments mutated: %+v", asstMsg.ToolCalls)
		}

		var toolMsg struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		_ = json.Unmarshal(got.Messages[3], &toolMsg)
		if len(toolMsg.Content) >= len(eightRows) {
			t.Fatalf("expected compacted tool content shorter than %d, got %d: %q", len(eightRows), len(toolMsg.Content), toolMsg.Content)
		}
	})

	rtkLog := strings.Join([]string{
		"   Compiling serde v1.0.210",
		"   Compiling tokio v1.40.0",
		"   Compiling hyper v1.4.1",
		"   Compiling tonic v0.12.3",
		"   Compiling tower v0.5.1",
		"   Compiling prost v0.13.3",
		"   Compiling zroute-dataplane v0.1.0",
		"FAIL tests::compression_test: assertion failed at src/lib.rs:42",
	}, "\n")

	rtkPayload, err := json.Marshal(map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{"role": "user", "content": "Run cargo test"},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": rtkLog},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("rtk_without_recovery_skipped_policy", func(t *testing.T) {
		var upstreamBody []byte
		up := mockUpstream(t, &upstreamBody)
		defer up.Close()

		var obs Observation
		h := newExecutor(up.URL, &compression.Dispatcher{Dataplane: dp}, func(o Observation) {
			obs = o
		})

		req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader(rtkPayload))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		req.Header.Set("X-ZRoute-Compression-Engine", "rtk")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}
		if obs.CompressionOutcome != "SKIPPED_POLICY" {
			t.Fatalf("expected CompressionOutcome SKIPPED_POLICY, got %q", obs.CompressionOutcome)
		}
		if !strings.Contains(string(upstreamBody), "Compiling serde") {
			t.Fatalf("expected original body at upstream, got %s", upstreamBody)
		}
	})

	t.Run("rtk_with_recovery_applied", func(t *testing.T) {
		var upstreamBody []byte
		up := mockUpstream(t, &upstreamBody)
		defer up.Close()

		var obs Observation
		rec := &recovery.Store{
			Artifacts: recovery.NewMemoryArtifacts(),
			State:     recovery.NewMemoryState(),
			TTL:       time.Minute,
		}
		h := newExecutor(up.URL, &compression.Dispatcher{Dataplane: dp, Recovery: rec}, func(o Observation) {
			obs = o
		})

		req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader(rtkPayload))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		req.Header.Set("X-ZRoute-Compression-Engine", "rtk")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}
		if obs.CompressionOutcome != "APPLIED" {
			t.Fatalf("expected CompressionOutcome APPLIED, got %q", obs.CompressionOutcome)
		}
		if !bytes.Equal(obs.Request, rtkPayload) {
			t.Fatal("obs.Request was mutated instead of holding original uncompressed snapshot")
		}

		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(upstreamBody, &got); err != nil {
			t.Fatalf("upstream body invalid JSON: %v", err)
		}
		toolContent := got.Messages[1].Content
		if strings.Contains(toolContent, "Compiling ") {
			t.Fatalf("expected Compiling lines to be stripped, got %q", toolContent)
		}
		if !strings.Contains(toolContent, "FAIL tests::compression_test") {
			t.Fatalf("expected FAIL line to be preserved, got %q", toolContent)
		}
	})

	t.Run("fail_open_when_dataplane_down", func(t *testing.T) {
		var upstreamBody []byte
		up := mockUpstream(t, &upstreamBody)
		defer up.Close()

		downDP, err := dataplane.New("/tmp/nonexistent-zroute.sock", 3, time.Second)
		if err != nil {
			t.Fatalf("dataplane.New failed: %v", err)
		}
		defer downDP.Close()

		var obs Observation
		h := newExecutor(up.URL, &compression.Dispatcher{Dataplane: downDP}, func(o Observation) {
			obs = o
		})

		reqBytes, err := json.Marshal(headroomPayload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader(reqBytes))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		req.Header.Set("X-ZRoute-Compression-Engine", "headroom")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}
		if obs.CompressionOutcome != "PASSTHROUGH_ERROR" {
			t.Fatalf("expected CompressionOutcome PASSTHROUGH_ERROR, got %q", obs.CompressionOutcome)
		}
		var got struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(upstreamBody, &got); err != nil {
			t.Fatalf("upstream body invalid JSON: %v", err)
		}
		if got.Messages[3].Content != eightRows {
			t.Fatalf("expected original tool content on fail-open, got %q", got.Messages[3].Content)
		}
	})
}

func compactJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("compactJSON failed: %v", err)
	}
	return buf.Bytes()
}
