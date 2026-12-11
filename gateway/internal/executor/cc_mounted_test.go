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
	"zroute/gateway/internal/connections"
)

func TestCCSyntheticMounted(t *testing.T) {
	reg, fixture := syntheticCC(t)
	p, _ := reg.Get("cc")
	t.Setenv(p.Identity.VersionEnvOverride, "7.6.5")
	t.Setenv(p.Identity.BuildRevisionEnvOverride, "mounted-build")
	box, _ := connections.NewCipher(bytes.Repeat([]byte{3}, 32))
	id := "11111111-1111-4111-8111-111111111112"
	secret, _ := json.Marshal(connections.Credentials{APIKey: "fake-upstream"})
	enc, _ := box.Encrypt(secret, id)
	called := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		raw, _ := io.ReadAll(r.Body)
		if r.Header.Get("User-Agent") != "fixture/7.6.5/mounted-build/test-entry" || r.Header.Get("X-Stainless-Package-Version") != "synthetic-packageVersion" || r.Header.Get("anthropic-beta") != "synthetic-beta" {
			t.Error(r.Header)
		}
		if !bytes.HasPrefix(raw, []byte(`{"system":`)) || !bytes.Contains(raw, []byte("version=7.6.5.mounted-build")) {
			t.Error(string(raw))
		}
		var body map[string]json.RawMessage
		json.Unmarshal(raw, &body)
		var metadata struct {
			UserID string `json:"user_id"`
		}
		json.Unmarshal(body["metadata"], &metadata)
		var identity map[string]string
		json.Unmarshal([]byte(metadata.UserID), &identity)
		if identity["session_id"] != r.Header.Get("X-Claude-Code-Session-Id") || len(identity["device_id"]) != 64 || identity["account_uuid"] != id {
			t.Error(identity)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"synthetic\",\"role\":\"assistant\",\"model\":\"m\",\"usage\":{\"input_tokens\":1}}}\n\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer up.Close()
	e := Executor{Registry: reg, Connections: connStore{[]connections.Connection{{ID: id, ProviderID: p.ID, Status: "active", AuthType: "api_key", Encrypted: enc, BaseURL: up.URL}}}, Cipher: box, Client: NewClient(true)}
	var observed Observation
	e.Observe = func(o Observation) { observed = o }
	h := auth.Service{Store: keyStore{}}.Middleware(&e)
	input := `{"model":"cc/m","max_tokens":1,"messages":[{"role":"user","content":"hi"}],"stream":false}`
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(input))
	req.Header.Set("Authorization", "Bearer fake-inference")
	req.Header.Set("User-Agent", "spoofed-client")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !called || w.Code != 200 || string(observed.Request) != input {
		t.Fatal(w.Code, w.Body.String())
	}
	_ = fixture
}
func TestCCContextCancellation(t *testing.T) {
	started, cancelled := make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(cancelled)
	}))
	defer up.Close()
	h := makeHandler(t, up.URL, "claude-code-compatible")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"cc/m","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`)).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer fake")
	done := make(chan struct{})
	go func() { h.ServeHTTP(httptest.NewRecorder(), r); close(done) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("CC not reached")
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("CC not cancelled")
	}
	<-done
}
