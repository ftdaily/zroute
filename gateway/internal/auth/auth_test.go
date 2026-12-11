package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	k   Key
	err error
}

func (s *fakeStore) FindByHash(context.Context, []byte) (Key, error) { return s.k, s.err }
func (s *fakeStore) Revision(context.Context, string) (int64, error) { return s.k.Revision, s.err }

type fakeState struct {
	k             Key
	err           error
	invalidations int
}

func (s *fakeState) Get(context.Context, []byte) (Key, error) { return s.k, s.err }
func (s *fakeState) Put(context.Context, []byte, Key) error   { return s.err }
func (s *fakeState) Invalidate(context.Context, []byte) error { s.invalidations++; return s.err }
func TestPolicyFallbackAndImmediateBan(t *testing.T) {
	pg := &fakeStore{k: Key{ID: "id", Status: "active", AllowedModels: []string{"p/model"}, Revision: 1}}
	state := &fakeState{err: errors.New("state down")}
	a := Service{Store: pg, State: state}
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	request := func(secret, model string) int {
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`"}`))
		if secret != "" {
			r.Header.Set("Authorization", "Bearer "+secret)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if n := request("", "p/model"); n != 401 {
		t.Fatal(n)
	}
	if n := request("test-secret", "other"); n != 403 {
		t.Fatal(n)
	}
	if n := request("test-secret", "p/model"); n != 204 {
		t.Fatal(n)
	}
	pg.err = errors.New("PG down")
	if n := request("test-secret", "p/model"); n != 503 {
		t.Fatal(n)
	}
	pg.err = nil
	state.err = nil
	state.k = pg.k
	pg.k.Status = "banned"
	pg.k.Revision++
	if n := request("test-secret", "p/model"); n != 403 {
		t.Fatal("stale cache authorized banned key", n)
	}
	pg.k.Status = "deactivated"
	pg.k.Revision++
	if n := request("test-secret", "p/model"); n != 401 {
		t.Fatal(n)
	}
	pg.k.Status = "active"
	past := time.Now().Add(-time.Second)
	pg.k.ExpiresAt = &past
	pg.k.Revision++
	if n := request("test-secret", "p/model"); n != 401 {
		t.Fatal(n)
	}
	_ = sha256.Sum256([]byte("test-secret"))
}
func TestUnavailableConfiguredState(t *testing.T) {
	s := ValkeyState{}
	ctx := context.Background()
	if _, err := s.Get(ctx, nil); err == nil {
		t.Fatal("nil state accepted")
	}
	if s.Put(ctx, nil, Key{}) == nil || s.Invalidate(ctx, nil) == nil {
		t.Fatal("configured outage silently disabled")
	}
}
func TestCredentialIngress(t *testing.T) {
	for _, tt := range []struct {
		path, authorization, apiKey string
		status                      int
	}{{"/v1/chat/completions", "", "test", 401}, {"/v1/messages", "", "test", 204}, {"/v1/messages/count_tokens", "", "test", 204}, {"/v1/messages", "Bearer test", "other", 400}, {"/v1/chat/completions", "Bearer test", "", 204}} {
		s := Service{Store: &fakeStore{k: Key{Status: "active", AllowedModels: []string{}, Revision: 1}}}
		h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
		r := httptest.NewRequest("POST", tt.path, strings.NewReader(`{"model":"literal"}`))
		r.Header.Set("Authorization", tt.authorization)
		r.Header.Set("x-api-key", tt.apiKey)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Fatal(tt, w.Code)
		}
	}
}
