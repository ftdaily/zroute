package auth

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDuplicateInferenceModelRejected(t *testing.T) {
	s := Service{Store: &fakeStore{k: Key{Status: "active", AllowedModels: []string{"allowed"}, Revision: 1}}}
	called := false
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"denied","Model":"allowed"}`))
	r.Header.Set("Authorization", "Bearer fake-key")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 || called {
		t.Fatal("ambiguous model accepted", w.Code)
	}
}
func TestKeyLogsOmitHashAndName(t *testing.T) {
	var b bytes.Buffer
	slog.New(slog.NewJSONHandler(&b, nil)).Info("key", "key", Key{ID: "id", Hash: []byte("fake-secret"), Name: "sensitive-name"})
	if strings.Contains(b.String(), "sensitive-name") || strings.Contains(b.String(), "Hash") {
		t.Fatal("unsafe key log", b.String())
	}
}
