package executor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"zroute/gateway/internal/auth"
)

type restrictedStore struct{}

func (restrictedStore) FindByHash(context.Context, []byte) (auth.Key, error) {
	return auth.Key{Status: "active", AllowedModels: []string{"openai/gpt-4o"}, Revision: 1}, nil
}
func (restrictedStore) Revision(context.Context, string) (int64, error) { return 1, nil }
func TestModelsPolicyAndDeferredCC(t *testing.T) {
	h := makeHandler(t, "http://127.0.0.1:1", "openai")
	r := httptest.NewRequest("GET", "/v1/models", nil)
	r.Header.Set("Authorization", "Bearer fake")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "openai/gpt-4o") || strings.Contains(w.Body.String(), "gpt-5") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestErrorBodyDoesNotEchoProviderSecrets(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		w.Write([]byte(`{"error":{"message":"fake-provider-key","authorization":"Bearer fake-provider-key"}}`))
	}))
	defer up.Close()
	h := makeHandler(t, up.URL, "openai")
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	r.Header.Set("Authorization", "Bearer fake")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var v map[string]any
	if w.Code != 503 || strings.Contains(w.Body.String(), "fake-provider-key") || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatal("unsafe error", w.Code, w.Body.String())
	}
}
