package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"zroute/gateway/internal/analytics"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/combo"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/executor"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/logs"
	"zroute/gateway/internal/registry"
)

func TestExecutorComboTelemetryPostgres(t *testing.T) {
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
	keyID, connectionID, comboID := httpx.ID(), httpx.ID(), httpx.ID()
	defer pool.Exec(ctx, "DELETE FROM call_logs WHERE api_key_id=$1", keyID)
	defer pool.Exec(ctx, "DELETE FROM analytics_usage WHERE api_key_id=$1", keyID)
	defer pool.Exec(ctx, "DELETE FROM api_keys WHERE id=$1", keyID)
	defer pool.Exec(ctx, "DELETE FROM combos WHERE id=$1", comboID)
	defer pool.Exec(ctx, "DELETE FROM provider_connections WHERE id=$1", connectionID)
	keyStore := auth.PGStore{Pool: pool}
	digest := sha256.Sum256([]byte("fake-inference"))
	_, err = keyStore.Create(ctx, auth.Key{ID: keyID, Name: "integration", Prefix: "test", Hash: digest[:], AllowedModels: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	box, _ := connections.NewCipher(bytes.Repeat([]byte{2}, 32))
	encrypted, _ := box.Encrypt([]byte(`{"apiKey":"fake-provider-secret"}`), connectionID)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		if b["model"] == "first" {
			w.WriteHeader(503)
			w.Write([]byte(`{"error":{"message":"first failed"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"test","object":"chat.completion","model":"second","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15},"debug":"fake-provider-secret"}`))
	}))
	defer up.Close()
	_, err = pool.Exec(ctx, "INSERT INTO provider_connections(id,provider_id,name,auth_type,credentials_enc,base_url_override) VALUES($1,'openai','test','api_key',$2,$3)", connectionID, encrypted, up.URL)
	if err != nil {
		t.Fatal(err)
	}
	comboStore := combo.PGStore{Pool: pool}
	c, err := comboStore.Save(ctx, combo.Combo{ID: comboID, Name: "integration-" + comboID, Strategy: "priority", AutoStrategy: "latency", Enabled: true, Models: []combo.Model{{Provider: "openai", Model: "first"}, {Provider: "openai", Model: "second"}}}, true)
	if err != nil || c.AutoStrategy != "latency" {
		t.Fatal("combo persisted", c, err)
	}
	reg, _ := registry.Load("../../../contracts/registry/providers")
	writer := logs.NewWriter(logs.PGStore{Pool: pool}, logs.Config{})
	defer writer.Close(ctx)
	e := &executor.Executor{Registry: reg, Connections: connections.PGStore{Pool: pool}, Cipher: box, Client: executor.NewClient(true), Combos: combo.Resolver{Store: comboStore}, Observe: func(o executor.Observation) {
		status, latency := int64(o.Status), o.Latency.Milliseconds()
		if err := writer.Submit(ctx, logs.Record{RequestID: o.RequestID, APIKeyID: o.KeyID, ModelRequested: o.Requested, ModelResolved: o.Resolved, ProviderID: o.ProviderID, ConnectionID: o.ConnectionID, ComboID: o.ComboID, StatusCode: &status, LatencyMs: &latency, TokensIn: &o.TokensIn, TokensOut: &o.TokensOut, RequestBody: o.Request, ResponseBody: o.Response, Secrets: o.Secrets, RequestHeaders: o.RequestHeaders, CompressionOutcome: "SKIPPED_POLICY", CacheStatus: "bypass"}); err != nil {
			t.Error(err)
		}
	}}
	h := New(Options{Version: "test", Inference: auth.Service{Store: keyStore}.Middleware, Executor: e, Admin: auth.Admin("fake-admin"), Mount: func(r chi.Router) {
		combo.Handler{Store: comboStore}.Routes(r)
		logs.Handler{Store: logs.PGStore{Pool: pool}}.Routes(r)
		analytics.Handler{Store: analytics.PGStore{Pool: pool}}.Routes(r)
	}})
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+c.Name+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer fake-inference")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err = writer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	records, err := (logs.PGStore{Pool: pool}).List(ctx, logs.Query{Limit: 10, APIKeyID: keyID, Source: "hot"})
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	if strings.Contains(string(records[0].ResponseBody), "fake-provider-secret") {
		t.Fatal("provider secret persisted")
	}
	if records[0].ModelResolved != "second" || *records[0].TokensIn != 12 {
		t.Fatal(records[0])
	}
	a, err := (analytics.PGStore{Pool: pool}).List(ctx, analytics.Query{Limit: 10, APIKeyID: keyID})
	if err != nil || len(a) != 1 || a[0].Requests != 1 || a[0].TokensIn != 12 || a[0].TokensOut != 3 {
		t.Fatal(a, err)
	}
	for _, path := range []string{"/api/usage/call-logs?source=hot&apiKeyId=" + keyID, "/api/usage/analytics?apiKeyId=" + keyID} {
		q := httptest.NewRequest("GET", path, nil)
		q.Header.Set("Authorization", "Bearer fake-admin")
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, q)
		if rw.Code != 200 {
			t.Fatal(path, rw.Code, rw.Body.String())
		}
	}
	_ = time.Second
}
