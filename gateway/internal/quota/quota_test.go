package quota

import (
	"context"
	"github.com/go-chi/chi/v5"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type memoryStore struct{ rows []Window }

func (s *memoryStore) Upsert(_ context.Context, w Window) error               { s.rows = []Window{w}; return nil }
func (s *memoryStore) List(context.Context, string, string) ([]Window, error) { return s.rows, nil }
func TestShortHeaderResetPreservesUsageWindow(t *testing.T) {
	s := &memoryStore{}
	q := Tracker{Store: s}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("x-ratelimit-limit-requests", "100")
	h.Set("x-ratelimit-remaining-requests", "99")
	h.Set("x-ratelimit-reset-requests", "1m")
	if err := q.Observe(context.Background(), "local", "test", "daily", h, Usage{Tokens: 12}, now); err != nil {
		t.Fatal(err)
	}
	if !s.rows[0].ResetAt.Equal(now.Add(24 * time.Hour)) {
		t.Fatal("short request reset clears daily usage", s.rows[0].ResetAt)
	}
}
func TestHeadersUsageAndRead(t *testing.T) {
	s := &memoryStore{}
	q := Tracker{Store: s}
	h := http.Header{}
	h.Set("x-ratelimit-limit-requests", "100")
	h.Set("x-ratelimit-remaining-requests", "97")
	h.Set("x-ratelimit-limit-tokens", "1000")
	h.Set("x-ratelimit-remaining-tokens", "800")
	h.Set("x-ratelimit-reset-requests", "10s")
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := q.Observe(context.Background(), "11111111-1111-4111-8111-111111111111", "test", "daily", h, Usage{}, now); err != nil {
		t.Fatal(err)
	}
	if len(s.rows) != 1 || s.rows[0].UsedRequests != 3 || s.rows[0].UsedTokens != 200 || !s.rows[0].ResetAt.Equal(now.Add(24*time.Hour)) {
		t.Fatal(s.rows)
	}
	r := chi.NewRouter()
	q.Routes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/quota", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"usedTokens":200`) {
		t.Fatal(w.Code, w.Body.String())
	}
	h.Set("x-ratelimit-remaining-requests", "101")
	if q.Observe(context.Background(), "id", "test", "daily", h, Usage{}, now) == nil {
		t.Fatal("impossible quota accepted")
	}
	a := http.Header{}
	a.Set("anthropic-ratelimit-requests-limit", "10")
	a.Set("anthropic-ratelimit-requests-remaining", "8")
	a.Set("anthropic-ratelimit-requests-reset", now.Add(time.Hour).Format(time.RFC3339))
	if err := q.Observe(context.Background(), "id", "claude", "5h", a, Usage{Tokens: 12, Requests: 1}, now); err != nil {
		t.Fatal(err)
	}
	if s.rows[0].UsedRequests != 2 || s.rows[0].UsedTokens != 12 {
		t.Fatal(s.rows)
	}
}
