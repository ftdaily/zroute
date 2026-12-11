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

type keyStore struct{}

func (keyStore) FindByHash(context.Context, []byte) (auth.Key, error) {
	return auth.Key{ID: "11111111-1111-4111-8111-111111111111", Status: "active", Revision: 1}, nil
}
func (keyStore) Revision(context.Context, string) (int64, error) { return 1, nil }

type connStore struct{ items []connections.Connection }

func (s connStore) Active(context.Context, string) ([]connections.Connection, error) {
	return s.items, nil
}
func makeHandler(t *testing.T, upstream string, provider string) http.Handler {
	t.Helper()
	r, err := registry.Load("../../../contracts/registry/providers")
	if err != nil {
		t.Fatal(err)
	}
	box, _ := connections.NewCipher(bytes.Repeat([]byte{1}, 32))
	secret, _ := json.Marshal(connections.Credentials{APIKey: "fake-provider-key"})
	enc, _ := box.Encrypt(secret, "11111111-1111-4111-8111-111111111112")
	c := connections.Connection{ID: "11111111-1111-4111-8111-111111111112", ProviderID: provider, Status: "active", AuthType: "api_key", Encrypted: enc, BaseURL: upstream}
	e := &Executor{Registry: r, Connections: connStore{[]connections.Connection{c}}, Cipher: box, Client: NewClient(true)}
	return auth.Service{Store: keyStore{}}.Middleware(e)
}
func TestGoldenNativeFixtures(t *testing.T) {
	for _, name := range []string{"openai_chat_nonstream", "openai_chat_stream", "anthropic_nonstream", "anthropic_stream"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile("../../../harness/fixtures/sanitized/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var f struct {
				Provider string          `json:"provider"`
				Request  json.RawMessage `json:"request"`
				Mock     struct {
					Status  int               `json:"status"`
					Headers map[string]string `json:"headers"`
					Body    json.RawMessage   `json:"body"`
					Events  []string          `json:"sse_events"`
				} `json:"mock_upstream"`
			}
			if err = json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			var expected map[string]any
			_ = json.Unmarshal(f.Request, &expected)
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(got, &body)
				if body["model"] != expected["model"] {
					t.Error("model mutated")
				}
				if r.Header.Get("Authorization") == "Bearer fake-inference-key" {
					t.Error("client credential forwarded")
				}
				if f.Provider == "anthropic" && r.Header.Get("x-api-key") != "fake-provider-key" {
					t.Error("wrong upstream auth")
				}
				for k, v := range f.Mock.Headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(f.Mock.Status)
				if len(f.Mock.Events) > 0 {
					for _, s := range f.Mock.Events {
						_, _ = io.WriteString(w, s)
						w.(http.Flusher).Flush()
					}
				} else {
					_, _ = w.Write(f.Mock.Body)
				}
			}))
			defer up.Close()
			h := makeHandler(t, up.URL, f.Provider)
			path := "/v1/chat/completions"
			if f.Provider == "anthropic" {
				path = "/v1/messages"
			}
			req := httptest.NewRequest("POST", path, bytes.NewReader(f.Request))
			req.Header.Set("Authorization", "Bearer fake-inference-key")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			if len(f.Mock.Events) > 0 {
				if w.Body.String() != strings.Join(f.Mock.Events, "") {
					t.Fatal("SSE not preserved")
				}
				if !w.Flushed {
					t.Fatal("not flushed")
				}
			} else {
				var a, b any
				_ = json.Unmarshal(f.Mock.Body, &a)
				_ = json.Unmarshal(w.Body.Bytes(), &b)
				x, _ := json.Marshal(a)
				y, _ := json.Marshal(b)
				if !bytes.Equal(x, y) {
					t.Fatal("JSON not preserved")
				}
			}
		})
	}
}
func TestClientCancellation(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(cancelled)
	}))
	defer up.Close()
	h := makeHandler(t, up.URL, "openai")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer fake-inference-key")
	done := make(chan struct{})
	go func() { h.ServeHTTP(httptest.NewRecorder(), req); close(done) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("upstream never reached")
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("upstream not cancelled")
	}
	<-done
}
