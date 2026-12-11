package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/connections"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/recovery"
	"zroute/gateway/internal/registry"
)

type mockCompressDP struct{}

func (mockCompressDP) Compress(_ context.Context, req *pb.CompressRequest) (*pb.CompressResponse, error) {
	out, _ := json.Marshal(map[string]any{
		"messages": []any{map[string]string{"role": "tool", "content": "FAIL: boom"}},
	})
	return &pb.CompressResponse{Outcome: pb.Outcome_OUTCOME_APPLIED, Body: out}, nil
}

func TestSessionAndCompressionOutcomeHeaders(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(b, &req)
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer up.Close()

	reg, err := registry.Load("../../../contracts/registry/providers")
	if err != nil {
		t.Fatal(err)
	}
	box, _ := connections.NewCipher(bytes.Repeat([]byte{1}, 32))
	secret, _ := json.Marshal(connections.Credentials{APIKey: "fake-key"})
	connID := "11111111-1111-4111-8111-111111111112"
	enc, _ := box.Encrypt(secret, connID)
	c := connections.Connection{ID: connID, ProviderID: "openai", Status: "active", AuthType: "api_key", Encrypted: enc, BaseURL: up.URL}

	rec := &recovery.Store{
		Artifacts: recovery.NewMemoryArtifacts(),
		State:     recovery.NewMemoryState(),
		TTL:       time.Minute,
	}
	ex := &Executor{
		Registry:    reg,
		Connections: connStore{[]connections.Connection{c}},
		Cipher:      box,
		Client:      NewClient(true),
		Compression: &compression.Dispatcher{Dataplane: mockCompressDP{}, Recovery: rec},
	}
	h := auth.Service{Store: keyStore{}}.Middleware(ex)

	rawBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"test"},{"role":"tool","tool_call_id":"call_1","content":"Compiling a\nCompiling b\nCompiling c\nFAIL: boom"}]}`
	customSession := "sess-custom-123"

	// Non-stream 200: headers set and recovery artifact retrievable under customSession.
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(rawBody))
	req.Header.Set("Authorization", "Bearer fake-inference-key")
	req.Header.Set("X-ZRoute-Compression-Engine", "rtk")
	req.Header.Set("X-ZRoute-Session-Id", customSession)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("non-stream failed: %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-ZRoute-Compression-Outcome"); got != "APPLIED" {
		t.Fatalf("expected X-ZRoute-Compression-Outcome=APPLIED, got %q", got)
	}
	ref := w.Header().Get("X-ZRoute-Recovery-Ref")
	if ref == "" {
		t.Fatal("expected non-empty X-ZRoute-Recovery-Ref")
	}
	orig, err := rec.Retrieve(context.Background(), "11111111-1111-4111-8111-111111111111", customSession, ref)
	if err != nil || !strings.Contains(string(orig), "Compiling a") {
		t.Fatalf("expected recovery artifact under customSession, got err=%v, orig=%q", err, orig)
	}

	// Stream 200: headers set before WriteHeader.
	streamBody := `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"test"},{"role":"tool","tool_call_id":"call_1","content":"Compiling a\nCompiling b\nCompiling c\nFAIL: boom"}]}`
	reqS := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(streamBody))
	reqS.Header.Set("Authorization", "Bearer fake-inference-key")
	reqS.Header.Set("X-ZRoute-Compression-Engine", "rtk")
	reqS.Header.Set("X-ZRoute-Session-Id", customSession)
	wS := httptest.NewRecorder()
	h.ServeHTTP(wS, reqS)

	if wS.Code != http.StatusOK {
		t.Fatalf("stream failed: %d %s", wS.Code, wS.Body.String())
	}
	if got := wS.Header().Get("X-ZRoute-Compression-Outcome"); got != "APPLIED" {
		t.Fatalf("stream expected X-ZRoute-Compression-Outcome=APPLIED, got %q", got)
	}
	if wS.Header().Get("X-ZRoute-Recovery-Ref") == "" {
		t.Fatal("stream expected non-empty X-ZRoute-Recovery-Ref")
	}
}
