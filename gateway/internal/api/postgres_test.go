package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/quota"
)

// The DSN must name an isolated test database with the baseline migration applied.
func TestPostgresCRUDAndQuota(t *testing.T) {
	dsn := os.Getenv("ZROUTE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL not configured")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys := auth.PGStore{Pool: pool}
	conns := connections.PGStore{Pool: pool}
	qs := quota.PGStore{Pool: pool}
	box, _ := connections.NewCipher(bytes.Repeat([]byte{3}, 32))
	var logs bytes.Buffer
	h := New(Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Version: "test", Admin: auth.Admin("local-test-admin"), Inference: auth.Service{Store: keys}.Middleware, Mount: func(r chi.Router) {
		auth.Handler{Store: keys}.Routes(r)
		connections.Handler{Store: conns, Cipher: box}.Routes(r)
		quota.Tracker{Store: qs}.Routes(r)
	}})
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/api/keys", "wrong", `{"name":"deny"}`); w.Code != 401 {
		t.Fatal("admin bypass", w.Code)
	}
	w := call("POST", "/api/keys", "local-test-admin", `{"name":"integration","allowedModels":["p/model"]}`)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var issued struct {
		Key    auth.Key `json:"key"`
		Secret string   `json:"secret"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &issued)
	defer pool.Exec(ctx, "DELETE FROM api_keys WHERE id=$1", issued.Key.ID)
	digest := sha256.Sum256([]byte(issued.Secret))
	k, err := keys.FindByHash(ctx, digest[:])
	if err != nil || k.ID != issued.Key.ID {
		t.Fatal("digest persistence", err)
	}
	if w = call("POST", "/v1/chat/completions", issued.Secret, `{"model":"other"}`); w.Code != 403 || !strings.Contains(w.Body.String(), "KEY_POLICY_DENIED") {
		t.Fatal(w.Code)
	}
	if w = call("POST", "/v1/chat/completions", issued.Secret, `{"model":"p/model"}`); w.Code != 503 || !strings.Contains(w.Body.String(), "UPSTREAM_UNAVAILABLE") {
		t.Fatal("auth did not reach executor boundary", w.Code)
	}
	stale := k
	k.AllowedModels = []string{"p/model", "p/other"}
	k, err = keys.Update(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = keys.Update(ctx, stale); err != auth.ErrConflict {
		t.Fatal("stale write not conflict", err)
	}
	if w = call("PATCH", "/api/keys/"+k.ID, "local-test-admin", `{"status":"banned","statusReason":"test"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call("POST", "/v1/chat/completions", issued.Secret, `{"model":"p/model"}`); w.Code != 403 {
		t.Fatal("ban", w.Code)
	}
	if w = call("GET", "/api/keys?limit=1", "local-test-admin", ""); w.Code != 200 {
		t.Fatal("list", w.Code, w.Body.String())
	}
	w = call("POST", "/api/providers", "local-test-admin", `{"providerId":"test-provider","name":"test","authType":"oauth","credentials":{"accessToken":"fake-oauth-secret","refreshToken":"fake-refresh"}}`)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var c connections.Connection
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	defer pool.Exec(ctx, "DELETE FROM provider_connections WHERE id=$1", c.ID)
	saved, err := conns.Get(ctx, c.ID)
	if err != nil || bytes.Contains(saved.Encrypted, []byte("fake-oauth-secret")) {
		t.Fatal("encrypted persistence", err)
	}
	p, err := box.Decrypt(saved.Encrypted, c.ID)
	if err != nil || !bytes.Contains(p, []byte("fake-oauth-secret")) {
		t.Fatal("decrypt", err)
	}
	if w = call("PATCH", "/api/providers/"+c.ID, "local-test-admin", `{"name":"updated","priority":2}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	saved, err = conns.Get(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	staleConnection := saved
	saved.Name = "concurrent"
	if _, err = conns.Save(ctx, saved, false); err != nil {
		t.Fatal(err)
	}
	if _, err = conns.Save(ctx, staleConnection, false); err != connections.ErrConflict {
		t.Fatal("stale connection update accepted", err)
	}
	q := quota.Tracker{Store: qs}
	for i := 0; i < 2; i++ {
		if err = q.Observe(ctx, c.ID, c.ProviderID, "daily", nil, quota.Usage{Requests: 1, Tokens: 7}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	windows, err := qs.List(ctx, c.ProviderID, c.ID)
	if err != nil || len(windows) != 1 || windows[0].UsedRequests != 2 || windows[0].UsedTokens != 14 {
		t.Fatal(windows, err)
	}
	if w = call("GET", "/api/usage/quota?connectionId="+c.ID, "local-test-admin", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"usedTokens":14`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call("DELETE", "/api/providers/"+c.ID, "local-test-admin", ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
	windows, err = qs.List(ctx, c.ProviderID, c.ID)
	if err != nil || len(windows) != 0 {
		t.Fatal("quota cascade", err)
	}
	if w = call("DELETE", "/api/keys/"+k.ID, "local-test-admin", ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
	for _, secret := range []string{issued.Secret, "fake-oauth-secret", "fake-refresh", "local-test-admin"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("secret logged")
		}
	}
}
