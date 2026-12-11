package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"zroute/gateway/internal/analytics"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/combo"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/connections"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/logs"
	"zroute/gateway/internal/quota"
	"zroute/gateway/internal/recovery"
	"zroute/gateway/internal/registry"
)

type mockAuthStore struct {
	keys map[[32]byte]auth.Key
	err  error
}

func (m mockAuthStore) FindByHash(_ context.Context, hash []byte) (auth.Key, error) {
	if m.err != nil {
		return auth.Key{}, m.err
	}
	var h [32]byte
	copy(h[:], hash)
	k, ok := m.keys[h]
	if !ok {
		return auth.Key{}, auth.ErrNotFound
	}
	return k, nil
}

func (m mockAuthStore) Revision(_ context.Context, id string) (int64, error) {
	if m.err != nil {
		return 0, m.err
	}
	for _, k := range m.keys {
		if k.ID == id {
			return k.Revision, nil
		}
	}
	return 0, auth.ErrNotFound
}

type mockState struct {
	err error
}

func (m mockState) Get(context.Context, []byte) (auth.Key, error) {
	if m.err != nil {
		return auth.Key{}, m.err
	}
	return auth.Key{}, errors.New("miss")
}
func (m mockState) Put(context.Context, []byte, auth.Key) error { return nil }
func (m mockState) Invalidate(context.Context, []byte) error    { return nil }

type mockComboStore struct {
	mu    sync.Mutex
	items map[string]combo.Combo
}

func (m *mockComboStore) Get(_ context.Context, id string) (combo.Combo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.items[id]
	if !ok {
		return combo.Combo{}, combo.ErrNotFound
	}
	return c, nil
}

func (m *mockComboStore) List(_ context.Context, _ int, _ string) ([]combo.Combo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]combo.Combo, 0, len(m.items))
	for _, c := range m.items {
		out = append(out, c)
	}
	return out, nil
}

func (m *mockComboStore) Save(_ context.Context, c combo.Combo, create bool) (combo.Combo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if create {
		if _, exists := m.items[c.ID]; exists {
			return combo.Combo{}, combo.ErrConflict
		}
	}
	c.UpdatedAt = time.Now()
	m.items[c.ID] = c
	return c, nil
}

func (m *mockComboStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, id)
	return nil
}

type mockQuotaStore struct{}

func (mockQuotaStore) Upsert(context.Context, quota.Window) error { return nil }
func (mockQuotaStore) List(context.Context, string, string) ([]quota.Window, error) {
	return []quota.Window{{ConnectionID: "conn-1", Provider: "openai", Window: "daily", UsedRequests: 10}}, nil
}

type mockConnStore struct{}

func (mockConnStore) Get(context.Context, string) (connections.Connection, error) {
	return connections.Connection{}, connections.ErrNotFound
}
func (mockConnStore) List(context.Context, int, string) ([]connections.Connection, error) {
	return nil, nil
}
func (mockConnStore) Save(_ context.Context, c connections.Connection, _ bool) (connections.Connection, error) {
	return c, nil
}
func (mockConnStore) Delete(context.Context, string) error { return nil }

type mockLogsStore struct {
	recs []logs.Record
}

func (m mockLogsStore) List(context.Context, logs.Query) ([]logs.Record, error) { return m.recs, nil }
func (m mockLogsStore) Get(_ context.Context, id string, _ time.Time) (logs.Record, error) {
	for _, r := range m.recs {
		if r.RequestID == id {
			return r, nil
		}
	}
	return logs.Record{}, errors.New("not found")
}

type mockAnalyticsStore struct{}

func (mockAnalyticsStore) List(context.Context, analytics.Query) ([]analytics.Aggregate, error) {
	return []analytics.Aggregate{{ProviderID: "openai", Model: "gpt-4o", Requests: 5, TokensIn: 100, TokensOut: 50}}, nil
}

type mockCacheBackend struct {
	flushed bool
}

func (m *mockCacheBackend) Stats(context.Context) (map[string]any, error) {
	return map[string]any{
		"exactHits":    3,
		"semanticHits": 1,
		"misses":       2,
		"entries":      4,
		"bytes":        1024,
		"available":    true,
	}, nil
}

func (m *mockCacheBackend) Flush(context.Context, string, string) (int, error) {
	m.flushed = true
	return 4, nil
}

type mockDataplane struct {
	calls int
}

func (m *mockDataplane) Compress(_ context.Context, req *pb.CompressRequest) (*pb.CompressResponse, error) {
	m.calls++
	var in struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(req.Body, &in)
	orig := ""
	if len(in.Messages) > 0 {
		orig = in.Messages[0].Content
	}
	compacted := orig
	if len(orig) > 20 {
		compacted = orig[:12] + "..."
	}
	out, _ := json.Marshal(map[string]any{
		"messages": []any{map[string]string{"role": "tool", "content": compacted}},
	})
	return &pb.CompressResponse{Outcome: pb.Outcome_OUTCOME_APPLIED, Body: out}, nil
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	if b.token != "" {
		r2.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(r2)
}

func allContractScopes(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../contracts/mcp/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var cat Catalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var scopes []string
	for _, tool := range cat.Tools {
		for _, sc := range tool.Scopes {
			if !seen[sc] {
				seen[sc] = true
				scopes = append(scopes, sc)
			}
		}
	}
	return scopes
}

func connectMCPClient(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	httpClient := &http.Client{
		Transport: bearerRoundTripper{token: token, base: http.DefaultTransport},
	}
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestExact44ToolInventory(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/mcp/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Tools []ToolDef `json:"tools"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	if len(contract.Tools) != 44 {
		t.Fatalf("expected 44 tools in contract, got %d", len(contract.Tools))
	}

	token := "zrt-all-scopes"
	store := mockAuthStore{keys: map[[32]byte]auth.Key{
		sha256.Sum256([]byte(token)): {
			ID:       "key-1",
			Status:   "active",
			Revision: 1,
			Scopes:   allContractScopes(t),
		},
	}}

	srv, err := New(Options{
		CatalogPath: "../../../contracts/mcp/tools.json",
		Auth:        auth.Service{Store: store},
	})
	if err != nil {
		t.Fatalf("mcp.New failed: %v", err)
	}

	ts := httptest.NewServer(srv.StreamHandler())
	t.Cleanup(func() {
		ts.CloseClientConnections()
		ts.Close()
	})

	session := connectMCPClient(t, ts.URL, token)
	res, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(res.Tools) != 44 {
		t.Fatalf("expected exactly 44 tools from tools/list, got %d", len(res.Tools))
	}

	expected := make(map[string]bool, 44)
	for _, ct := range contract.Tools {
		expected[ct.Name] = true
	}
	got := make(map[string]bool, len(res.Tools))
	for _, gt := range res.Tools {
		got[gt.Name] = true
		if !expected[gt.Name] {
			t.Errorf("unexpected tool in tools/list: %s", gt.Name)
		}
	}
	for name := range expected {
		if !got[name] {
			t.Errorf("missing contracted tool in tools/list: %s", name)
		}
	}
}

func TestAuthAndScopeEnforcement(t *testing.T) {
	activeTok := "zrt-read-only"
	bannedTok := "zrt-banned"
	expiredTok := "zrt-expired"
	past := time.Now().Add(-time.Hour)

	store := mockAuthStore{keys: map[[32]byte]auth.Key{
		sha256.Sum256([]byte(activeTok)): {
			ID:       "key-ro",
			Status:   "active",
			Revision: 1,
			Scopes:   []string{"read:tools", "read:combos"},
		},
		sha256.Sum256([]byte(bannedTok)): {
			ID:       "key-ban",
			Status:   "banned",
			Revision: 1,
		},
		sha256.Sum256([]byte(expiredTok)): {
			ID:        "key-exp",
			Status:    "active",
			Revision:  1,
			ExpiresAt: &past,
		},
	}}

	srv, err := New(Options{
		CatalogPath: "../../../contracts/mcp/tools.json",
		Auth:        auth.Service{Store: store, State: mockState{}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// HTTP-level auth tests on /api/mcp/stream and /api/mcp/status.
	for _, tc := range []struct {
		name   string
		token  string
		target string
		want   int
	}{
		{"missing_token", "", "stream", http.StatusUnauthorized},
		{"invalid_token", "zrt-unknown", "stream", http.StatusUnauthorized},
		{"banned_token", bannedTok, "stream", http.StatusForbidden},
		{"expired_token", expiredTok, "stream", http.StatusUnauthorized},
		{"status_missing_read_health", activeTok, "status", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/mcp/"+tc.target, nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			if tc.target == "status" {
				srv.StatusHandler().ServeHTTP(w, req)
			} else {
				srv.StreamHandler().ServeHTTP(w, req)
			}
			if w.Code != tc.want {
				t.Fatalf("got HTTP %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}

	// Fail-closed 503 when both Valkey-State and PG are down.
	t.Run("fail_closed_when_auth_backends_down", func(t *testing.T) {
		downSrv, err := New(Options{
			CatalogPath: "../../../contracts/mcp/tools.json",
			Auth: auth.Service{
				Store: mockAuthStore{err: errors.New("pg down")},
				State: mockState{err: errors.New("valkey down")},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/mcp/status", nil)
		req.Header.Set("Authorization", "Bearer "+activeTok)
		w := httptest.NewRecorder()
		downSrv.StatusHandler().ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("got HTTP %d, want 503", w.Code)
		}
	})

	// Scope filtering in tools/list and FORBIDDEN_SCOPE in tools/call.
	ts := httptest.NewServer(srv.StreamHandler())
	t.Cleanup(func() {
		ts.CloseClientConnections()
		ts.Close()
	})
	session := connectMCPClient(t, ts.URL, activeTok)

	listRes, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	// With read:tools + read:combos, only omniroute_tool_search, omniroute_list_combos, omniroute_get_combo_metrics should be visible.
	if len(listRes.Tools) != 3 {
		t.Fatalf("expected 3 visible tools for read:tools+read:combos, got %d", len(listRes.Tools))
	}

	for _, denied := range []struct {
		name string
		args map[string]any
	}{
		{"omniroute_switch_combo", map[string]any{"comboId": "c1", "active": true}},
		{"omniroute_compression_preview", map[string]any{"text": "hello"}},
		{"obsidian_check_status", map[string]any{}},
		{"omniroute_agent_skills_list", map[string]any{}},
		{"omniroute_cache_flush", map[string]any{}},
	} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      denied.name,
			Arguments: denied.args,
		})
		if err != nil {
			t.Fatalf("CallTool(%s) protocol error: %v", denied.name, err)
		}
		if !res.IsError {
			t.Fatalf("expected IsError=true for %s without scope", denied.name)
		}
		txt := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(txt, "FORBIDDEN_SCOPE") {
			t.Fatalf("expected FORBIDDEN_SCOPE for %s, got %s", denied.name, txt)
		}
	}
}

func TestAll44ToolsSmoke(t *testing.T) {
	// Mock Obsidian Local REST API.
	obsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			_, _ = w.Write([]byte(`{"authenticated":true,"vault":"test-vault"}`))
		case strings.HasPrefix(r.URL.Path, "/search/simple/"):
			_, _ = w.Write([]byte(`[{"filename":"note.md","score":0.9,"matches":[{"context":"hello world"}]}]`))
		case r.URL.Path == "/vault/note.md":
			_, _ = w.Write([]byte("# Note\nHello"))
		case r.URL.Path == "/vault/":
			_, _ = w.Write([]byte(`{"files":["note.md","dir/"]}`))
		case r.URL.Path == "/active/":
			_, _ = w.Write([]byte(`{"path":"note.md","content":"# Note"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer obsSrv.Close()

	reg, err := registry.Load("../../../contracts/registry/providers")
	if err != nil {
		t.Fatal(err)
	}
	dp := &mockDataplane{}
	rec := &recovery.Store{
		Artifacts: recovery.NewMemoryArtifacts(),
		State:     recovery.NewMemoryState(),
		TTL:       time.Minute,
	}
	disp := &compression.Dispatcher{Dataplane: dp, Recovery: rec}
	combos := &mockComboStore{items: map[string]combo.Combo{
		"combo-1": {
			ID:       "combo-1",
			Name:     "combo-1",
			Strategy: "priority",
			Enabled:  true,
			Models:   []combo.Model{{Provider: "openai", Model: "gpt-4o"}},
		},
	}}
	cacheBackend := &mockCacheBackend{}
	execMock := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp-1","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	})

	token := "zrt-smoke-all"
	keyID := "11111111-1111-4111-8111-111111111111"
	store := mockAuthStore{keys: map[[32]byte]auth.Key{
		sha256.Sum256([]byte(token)): {
			ID:       keyID,
			Status:   "active",
			Revision: 1,
			Scopes:   allContractScopes(t),
		},
	}}

	srv, err := New(Options{
		CatalogPath: "../../../contracts/mcp/tools.json",
		Auth:        auth.Service{Store: store},
		Executor:    execMock,
		Registry:    reg,
		Combos:      combos,
		Quota:       mockQuotaStore{},
		Connections: mockConnStore{},
		Logs:        mockLogsStore{recs: []logs.Record{{RequestID: "req-123", ProviderID: "openai", ModelRequested: "gpt-4o", ModelResolved: "gpt-4o", CacheStatus: "bypass", CompressionOutcome: "APPLIED"}}},
		Analytics:   mockAnalyticsStore{},
		Cache:       cacheBackend,
		Compression: disp,
		Recovery:    rec,
		ObsidianURL: obsSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.StreamHandler())
	t.Cleanup(func() {
		ts.CloseClientConnections()
		ts.Close()
	})
	session := connectMCPClient(t, ts.URL, token)

	// Save a recovery artifact bound to this keyID + MCP session ID so omniroute_ccr_retrieve succeeds.
	ccrRef, err := rec.Save(context.Background(), keyID, session.ID(), []byte("line1\nline2\nerror: boom\nline4"))
	if err != nil {
		t.Fatalf("rec.Save failed: %v", err)
	}

	calls := map[string]map[string]any{
		"omniroute_tool_search":                     {"query": "compression"},
		"omniroute_get_health":                      {},
		"omniroute_list_combos":                     {},
		"omniroute_get_combo_metrics":               {"comboId": "combo-1"},
		"omniroute_switch_combo":                    {"comboId": "combo-1", "active": true},
		"omniroute_create_combo":                    {"name": "combo-2", "models": []any{map[string]any{"provider": "openai", "model": "gpt-4o"}}},
		"omniroute_check_quota":                     {},
		"omniroute_route_request":                   {"model": "gpt-4o", "messages": []any{map[string]any{"role": "user", "content": "hi"}}},
		"omniroute_cost_report":                     {"period": "day"},
		"omniroute_list_models_catalog":             {},
		"omniroute_simulate_route":                  {"model": "openai/gpt-4o", "promptTokenEstimate": 100},
		"omniroute_set_budget_guard":                {"maxCost": 10.5, "action": "alert"},
		"omniroute_set_routing_strategy":            {"comboId": "combo-1", "strategy": "round-robin"},
		"omniroute_set_resilience_profile":          {"profile": "balanced"},
		"omniroute_test_combo":                      {"comboId": "combo-1", "testPrompt": "ping"},
		"omniroute_get_provider_metrics":            {"provider": "openai"},
		"omniroute_best_combo_for_task":             {"taskType": "coding"},
		"omniroute_explain_route":                   {"requestId": "req-123"},
		"omniroute_pick_fastest_model":              {},
		"omniroute_get_session_snapshot":            {},
		"omniroute_cache_stats":                     {},
		"omniroute_cache_flush":                     {},
		"omniroute_compression_status":              {},
		"omniroute_compression_configure":           {"profile": "Adaptive Safe"},
		"omniroute_set_compression_engine":          {"engine": "headroom"},
		"omniroute_list_compression_combos":         {},
		"omniroute_compression_combo_stats":         {},
		"omniroute_ccr_retrieve":                    {"hash": ccrRef, "mode": "grep", "pattern": "boom"},
		"omniroute_ccr_stats":                       {},
		"omniroute_list_compression_engines":        {},
		"omniroute_get_compression_engine":          {"engineId": "headroom"},
		"omniroute_update_compression_engine":       {"engineId": "headroom", "config": map[string]any{"minRows": 5}},
		"omniroute_list_compression_rules":          {},
		"omniroute_list_compression_language_packs": {},
		"omniroute_compression_preview":             {"text": strings.Repeat("compressible text ", 5), "pipeline": []string{"headroom"}},
		"omniroute_compression_compare":             {"text": strings.Repeat("compressible text ", 5), "engineIds": []string{"headroom", "rtk"}},
		"omniroute_agent_skills_list":               {},
		"omniroute_agent_skills_get":                {"id": "routing-combos"},
		"omniroute_agent_skills_coverage":           {},
		"obsidian_check_status":                     {},
		"obsidian_search_simple":                    {"query": "hello"},
		"obsidian_read_note":                        {"path": "note.md"},
		"obsidian_list_vault":                       {},
		"obsidian_get_active_file":                  {},
	}

	if len(calls) != 44 {
		t.Fatalf("expected 44 smoke calls, got %d", len(calls))
	}

	for name, args := range calls {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      name,
			Arguments: args,
		})
		if err != nil {
			t.Fatalf("CallTool(%s) returned protocol error: %v", name, err)
		}
		if res.IsError {
			txt := ""
			if len(res.Content) > 0 {
				if tc, ok := res.Content[0].(*mcp.TextContent); ok {
					txt = tc.Text
				}
			}
			t.Fatalf("CallTool(%s) returned tool error: %s", name, txt)
		}
	}

	if dp.calls < 3 {
		t.Fatalf("expected preview+compare to route through Phase 3 dispatcher/dataplane, got %d calls", dp.calls)
	}
	if !cacheBackend.flushed {
		t.Fatal("expected omniroute_cache_flush to invoke CacheBackend.Flush")
	}

	// Verify Obsidian fails fast (< 1s) when vault URL is closed/unreachable.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()

	unreachableSrv, err := New(Options{
		CatalogPath:     "../../../contracts/mcp/tools.json",
		Auth:            auth.Service{Store: store},
		ObsidianURL:     closedURL,
		ObsidianTimeout: 500 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts2 := httptest.NewServer(unreachableSrv.StreamHandler())
	t.Cleanup(func() {
		ts2.CloseClientConnections()
		ts2.Close()
	})
	sess2 := connectMCPClient(t, ts2.URL, token)

	start := time.Now()
	res, err := sess2.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "obsidian_read_note",
		Arguments: map[string]any{"path": "note.md"},
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "DEPENDENCY_UNAVAILABLE") {
		t.Fatalf("expected DEPENDENCY_UNAVAILABLE on closed Obsidian URL, got %+v", res)
	}
	if elapsed >= time.Second {
		t.Fatalf("expected Obsidian fail-fast < 1s, took %v", elapsed)
	}

	// Verify /api/mcp/status returns visibleToolCount == 44.
	req := httptest.NewRequest(http.MethodGet, "/api/mcp/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	srv.StatusHandler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status handler returned %d: %s", w.Code, w.Body.String())
	}
	var statusBody struct {
		Enabled          bool     `json:"enabled"`
		VisibleToolCount int      `json:"visibleToolCount"`
		Transports       []string `json:"transports"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &statusBody); err != nil {
		t.Fatal(err)
	}
	if !statusBody.Enabled || statusBody.VisibleToolCount != 44 {
		t.Fatalf("unexpected /api/mcp/status body: %+v", statusBody)
	}
	_ = bytes.NewReader(nil)
}

func TestMCPServerToolsListRejectsUnauthenticatedDirectCall(t *testing.T) {
	srv, err := New(Options{
		CatalogPath: "../../../contracts/mcp/tools.json",
		Auth:        auth.Service{Store: mockAuthStore{}},
	})
	if err != nil {
		t.Fatalf("mcp.New failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSess, err := srv.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = serverSess.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "direct-unauth", Version: "1.0.0"}, nil)
	clientSess, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = clientSess.Close() })

	_, err = clientSess.ListTools(ctx, &mcp.ListToolsParams{})
	if err == nil {
		t.Fatal("expected ListTools without auth.Principal to fail, got nil error")
	}
	if !strings.Contains(err.Error(), "UNAUTHORIZED") {
		t.Fatalf("expected UNAUTHORIZED error, got %v", err)
	}
}

type sessionHeaderRoundTripper struct {
	token   string
	session string
	base    http.RoundTripper
}

func (rt sessionHeaderRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	if rt.token != "" {
		r2.Header.Set("Authorization", "Bearer "+rt.token)
	}
	if rt.session != "" {
		r2.Header.Set("X-ZRoute-Session-Id", rt.session)
	}
	return rt.base.RoundTrip(r2)
}

func TestMCPCCRRetrieveCrossTenantAndCrossSessionIsolation(t *testing.T) {
	rec := &recovery.Store{
		Artifacts: recovery.NewMemoryArtifacts(),
		State:     recovery.NewMemoryState(),
		TTL:       time.Minute,
	}
	secretContent := "tenant-alpha confidential tool output"
	ref, err := rec.Save(context.Background(), "tenant-alpha", "session-alpha", []byte(secretContent))
	if err != nil {
		t.Fatalf("rec.Save failed: %v", err)
	}

	tokAlpha := "zrt-alpha"
	tokBeta := "zrt-beta"
	store := mockAuthStore{keys: map[[32]byte]auth.Key{
		sha256.Sum256([]byte(tokAlpha)): {
			ID:       "tenant-alpha",
			Status:   "active",
			Revision: 1,
			Scopes:   []string{"read:compression"},
		},
		sha256.Sum256([]byte(tokBeta)): {
			ID:       "tenant-beta",
			Status:   "active",
			Revision: 1,
			Scopes:   []string{"read:compression"},
		},
	}}

	srv, err := New(Options{
		CatalogPath: "../../../contracts/mcp/tools.json",
		Auth:        auth.Service{Store: store},
		Recovery:    rec,
	})
	if err != nil {
		t.Fatalf("mcp.New failed: %v", err)
	}

	ts := httptest.NewServer(srv.StreamHandler())
	t.Cleanup(func() {
		ts.CloseClientConnections()
		ts.Close()
	})

	callCCR := func(token, sessionID string) *mcp.CallToolResult {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "isolation-test", Version: "1.0.0"}, nil)
		httpClient := &http.Client{
			Transport: sessionHeaderRoundTripper{token: token, session: sessionID, base: http.DefaultTransport},
		}
		sess, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint:   ts.URL,
			HTTPClient: httpClient,
		}, nil)
		if err != nil {
			t.Fatalf("client.Connect failed: %v", err)
		}
		defer sess.Close()
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "omniroute_ccr_retrieve",
			Arguments: map[string]any{"hash": ref, "mode": "full"},
		})
		if err != nil {
			t.Fatalf("CallTool failed with protocol error: %v", err)
		}
		return res
	}

	// 1. Cross-tenant: tenant-beta with session-alpha -> NOT_FOUND
	resBeta := callCCR(tokBeta, "session-alpha")
	if !resBeta.IsError {
		t.Fatal("expected IsError=true for cross-tenant retrieval")
	}
	if txt := resBeta.Content[0].(*mcp.TextContent).Text; !strings.Contains(txt, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for cross-tenant retrieval, got %s", txt)
	}

	// 2. Cross-session: tenant-alpha with session-beta -> NOT_FOUND
	resWrongSess := callCCR(tokAlpha, "session-beta")
	if !resWrongSess.IsError {
		t.Fatal("expected IsError=true for cross-session retrieval")
	}
	if txt := resWrongSess.Content[0].(*mcp.TextContent).Text; !strings.Contains(txt, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for cross-session retrieval, got %s", txt)
	}

	// 3. Matching tenant-alpha + session-alpha -> succeeds with verbatim content
	resOK := callCCR(tokAlpha, "session-alpha")
	if resOK.IsError {
		t.Fatalf("expected IsError=false for owner retrieval, got %s", resOK.Content[0].(*mcp.TextContent).Text)
	}
	if txt := resOK.Content[0].(*mcp.TextContent).Text; !strings.Contains(txt, secretContent) {
		t.Fatalf("expected verbatim content %q, got %s", secretContent, txt)
	}
}
