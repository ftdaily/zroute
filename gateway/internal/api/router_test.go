package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthAndSafeAccessLog(t *testing.T) {
	var logs bytes.Buffer
	h := New(Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Version: "test"})
	r := httptest.NewRequest("GET", "/api/health?token=secret-query", nil)
	r.Header.Set("Authorization", "Bearer secret-header")
	r.Header.Set("X-Request-Id", "secret-client-id")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["version"] != "test" || body["status"] != "degraded" {
		t.Fatal(body)
	}
	if w.Header().Get("X-Request-Id") == "" {
		t.Fatal("missing correlation ID")
	}
	for _, s := range []string{"secret-query", "secret-header", "secret-client-id"} {
		if strings.Contains(logs.String(), s) {
			t.Fatal("logged untrusted secret")
		}
	}
}
