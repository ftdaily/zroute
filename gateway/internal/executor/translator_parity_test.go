package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/registry"
)

func makeTranslatorHandler(t *testing.T, upstream string, provider string) http.Handler {
	t.Helper()
	return makeHandler(t, upstream, provider)
}

func TestExecutorTranslatorParityEndToEnd(t *testing.T) {
	t.Run("openai_to_anthropic_nonstream_and_stream", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, _ := io.ReadAll(r.Body)
			var req map[string]any
			_ = json.Unmarshal(got, &req)
			if req["system"] == nil {
				t.Errorf("expected hoisted system block, got %s", got)
			}
			if stream, _ := req["stream"].(bool); stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-4-20250514\",\"content\":[],\"usage\":{\"input_tokens\":10,\"output_tokens\":1}}}\n\n")
				_, _ = io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
				_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n")
				_, _ = io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
				_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n")
				_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-20250514","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":2}}`)
		}))
		defer up.Close()

		h := makeTranslatorHandler(t, up.URL, "anthropic")

		// Non-stream
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"anthropic/claude-sonnet-4-6","messages":[{"role":"system","content":"Be brief"},{"role":"user","content":"Hi"}]}`))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"chat.completion"`) {
			t.Fatalf("non-stream failed: %d %s", w.Code, w.Body.String())
		}

		// Stream
		reqS := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"anthropic/claude-sonnet-4-6","stream":true,"messages":[{"role":"system","content":"Be brief"},{"role":"user","content":"Hi"}]}`))
		reqS.Header.Set("Authorization", "Bearer fake-inference-key")
		wS := httptest.NewRecorder()
		h.ServeHTTP(wS, reqS)
		if wS.Code != 200 || !strings.Contains(wS.Body.String(), `"chat.completion.chunk"`) || !strings.Contains(wS.Body.String(), `[DONE]`) {
			t.Fatalf("stream failed: %d %s", wS.Code, wS.Body.String())
		}
	})

	t.Run("anthropic_to_openai_nonstream_and_stream", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, _ := io.ReadAll(r.Body)
			var req map[string]any
			_ = json.Unmarshal(got, &req)
			if stream, _ := req["stream"].(bool); stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hi\"}}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1}}\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`)
		}))
		defer up.Close()

		h := makeTranslatorHandler(t, up.URL, "openai")

		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"openai/gpt-4o","max_tokens":128,"messages":[{"role":"user","content":"Hi"}]}`))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"message"`) {
			t.Fatalf("non-stream failed: %d %s", w.Code, w.Body.String())
		}

		reqS := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"openai/gpt-4o","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"Hi"}]}`))
		reqS.Header.Set("Authorization", "Bearer fake-inference-key")
		wS := httptest.NewRecorder()
		h.ServeHTTP(wS, reqS)
		if wS.Code != 200 || !strings.Contains(wS.Body.String(), "event: message_start") || !strings.Contains(wS.Body.String(), "event: message_stop") {
			t.Fatalf("stream failed: %d %s", wS.Code, wS.Body.String())
		}
	})

	t.Run("cc_stream_accumulate_and_constraints", func(t *testing.T) {
		rawFix, err := os.ReadFile("../../../harness/fixtures/sanitized/parity_cc_stream_accumulate.json")
		if err != nil {
			t.Fatal(err)
		}
		var fix struct {
			RequestInput  json.RawMessage `json:"request_input"`
			UpstreamCCSSE []string        `json:"upstream_cc_sse"`
		}
		_ = json.Unmarshal(rawFix, &fix)

		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, _ := io.ReadAll(r.Body)
			var req map[string]any
			_ = json.Unmarshal(got, &req)
			if req["stream"] != true {
				t.Errorf("expected CC force stream=true, got %v", req["stream"])
			}
			if req["temperature"] != float64(1) {
				t.Errorf("expected CC enforceThinkingTemperature=1, got %v", req["temperature"])
			}
			if _, hasTopP := req["top_p"]; hasTopP {
				t.Errorf("expected top_p deleted when thinking active")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, ev := range fix.UpstreamCCSSE {
				_, _ = io.WriteString(w, ev)
			}
		}))
		defer up.Close()

		reg, err := registry.Load("../../../contracts/registry/providers")
		if err != nil {
			t.Fatal(err)
		}
		box, _ := connections.NewCipher(bytes.Repeat([]byte{1}, 32))
		secret, _ := json.Marshal(connections.Credentials{APIKey: "fake-cc-key"})
		connID := "11111111-1111-4111-8111-111111111112"
		enc, _ := box.Encrypt(secret, connID)
		c := connections.Connection{ID: connID, ProviderID: "claude-code-compatible", Status: "active", AuthType: "api_key", Encrypted: enc, BaseURL: up.URL}
		ex := &Executor{Registry: reg, Connections: connStore{[]connections.Connection{c}}, Cipher: box, Client: NewClient(true)}
		h := auth.Service{Store: keyStore{}}.Middleware(ex)

		var reqObj map[string]any
		_ = json.Unmarshal(fix.RequestInput, &reqObj)
		reqObj["model"] = "claude-code-compatible/claude-sonnet-4-6"
		reqBytes, _ := json.Marshal(reqObj)

		req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader(reqBytes))
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"tool_calls"`) {
			t.Fatalf("CC accumulate failed: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("responses_endpoint_and_midstream_cancellation", func(t *testing.T) {
		cancelled := make(chan struct{})
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"part1\"}}]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(cancelled)
		}))
		defer up.Close()

		gw := httptest.NewServer(makeTranslatorHandler(t, up.URL, "openai"))
		defer gw.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		req, err := http.NewRequestWithContext(ctx, "POST", gw.URL+"/v1/responses", strings.NewReader(`{"model":"openai/gpt-4o","stream":true,"input":"Hello"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer fake-inference-key")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		buf := make([]byte, 4096)
		n, err := resp.Body.Read(buf)
		if err != nil && n == 0 {
			t.Fatalf("read first SSE chunk failed: %v", err)
		}
		firstChunk := string(buf[:n])
		if !strings.Contains(firstChunk, "response.created") {
			t.Fatalf("expected response.created in first chunk, got %s", firstChunk)
		}

		cancel()
		_ = resp.Body.Close()
		select {
		case <-cancelled:
		case <-time.After(time.Second):
			t.Fatal("upstream was not cancelled on mid-stream client disconnect")
		}
	})
}
