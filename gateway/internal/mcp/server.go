package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/valkey-io/valkey-go"
	"zroute/gateway/internal/analytics"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/combo"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/logs"
	"zroute/gateway/internal/quota"
	"zroute/gateway/internal/recovery"
	"zroute/gateway/internal/registry"
)

// CacheBackend abstracts response-cache stats and tenant-scoped flushing.
type CacheBackend interface {
	Stats(ctx context.Context) (map[string]any, error)
	Flush(ctx context.Context, tenant, scope string) (int, error)
}

// ValkeyCacheBackend implements CacheBackend against Valkey-Cache.
type ValkeyCacheBackend struct {
	Client valkey.Client
}

func (v ValkeyCacheBackend) Stats(ctx context.Context) (map[string]any, error) {
	if v.Client == nil {
		return nil, context.DeadlineExceeded
	}
	if err := v.Client.Do(ctx, v.Client.B().Ping().Build()).Error(); err != nil {
		return nil, err
	}
	dbSize, _ := v.Client.Do(ctx, v.Client.B().Dbsize().Build()).AsInt64()
	return map[string]any{
		"exactHits":    0,
		"semanticHits": 0,
		"misses":       0,
		"entries":      dbSize,
		"bytes":        0,
		"available":    true,
	}, nil
}

func (v ValkeyCacheBackend) Flush(ctx context.Context, tenant, _ string) (int, error) {
	if v.Client == nil {
		return 0, context.DeadlineExceeded
	}
	pattern := "zroute:cache:*"
	if tenant != "" {
		pattern = "zroute:cache:" + tenant + ":*"
	}
	keys, err := v.Client.Do(ctx, v.Client.B().Keys().Pattern(pattern).Build()).AsStrSlice()
	if err != nil {
		return 0, err
	}
	if len(keys) == 0 {
		return 0, nil
	}
	deleted, err := v.Client.Do(ctx, v.Client.B().Del().Key(keys...).Build()).AsInt64()
	return int(deleted), err
}

// Options configures the MCP server and its gateway/dataplane backends.
type Options struct {
	CatalogPath     string
	Version         string
	Logger          *slog.Logger
	Auth            auth.Service
	ScopeResolver   func(context.Context, auth.Key) []string
	Health          func() bool
	Executor        http.Handler
	Registry        *registry.Registry
	Combos          combo.Store
	Quota           quota.Store
	Connections     connections.Store
	Logs            logs.Store
	Analytics       analytics.Store
	Cache           CacheBackend
	Compression     *compression.Dispatcher
	Recovery        *recovery.Store
	ObsidianURL     string
	ObsidianToken   string
	ObsidianTimeout time.Duration
}

// Server hosts the 44-tool MCP server and HTTP transport handlers.
type Server struct {
	opts      Options
	catalog   *Catalog
	mcpServer *mcp.Server
	compReg   *CompressionRegistry
	startedAt time.Time
	stream    http.Handler
}

// New creates and initializes the MCP server from contracts/mcp/tools.json.
func New(opts Options) (*Server, error) {
	if opts.ObsidianURL == "" {
		opts.ObsidianURL = os.Getenv("ZROUTE_OBSIDIAN_URL")
	}
	if opts.ObsidianToken == "" {
		opts.ObsidianToken = os.Getenv("ZROUTE_OBSIDIAN_TOKEN")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Version == "" {
		opts.Version = "0.1.0"
	}

	cat, err := LoadCatalog(opts.CatalogPath)
	if err != nil {
		return nil, err
	}

	s := &Server{
		opts:      opts,
		catalog:   cat,
		compReg:   newCompressionRegistry(),
		startedAt: time.Now(),
	}

	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "zroute-mcp",
		Version: opts.Version,
	}, nil)
	srv.AddReceivingMiddleware(s.scopeMiddleware())

	handlers := s.toolHandlers()
	for _, def := range cat.Tools {
		h, ok := handlers[def.Name]
		if !ok {
			return nil, fmt.Errorf("missing handler for contracted MCP tool %q", def.Name)
		}
		tool := &mcp.Tool{
			Name:         def.Name,
			Description:  def.Description,
			InputSchema:  sanitizeSchemaForRE2(def.RequestSchema),
			OutputSchema: sanitizeSchemaForRE2(def.ResponseSchema),
		}
		mcp.AddTool[map[string]any, any](srv, tool, h)
	}
	s.mcpServer = srv

	streamHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return s.mcpServer
	}, &mcp.StreamableHTTPOptions{
		Logger:                     opts.Logger,
		DisableLocalhostProtection: true,
	})
	s.stream = opts.Auth.Authenticate(injectRequestContext(streamHandler))
	return s, nil
}

// StreamHandler serves authenticated Streamable HTTP requests at /api/mcp/stream.
func (s *Server) StreamHandler() http.Handler {
	return s.stream
}

// SSEHandler serves authenticated GET compatibility streams at /api/mcp/sse.
func (s *Server) SSEHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpx.Error(w, http.StatusBadRequest, "INVALID_ARGUMENT")
			return
		}
		s.stream.ServeHTTP(w, r)
	})
}

// StatusHandler serves authenticated status metadata at /api/mcp/status.
func (s *Server) StatusHandler() http.Handler {
	return s.opts.Auth.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, ok := auth.Principal(r.Context())
		if !ok {
			httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED")
			return
		}
		if !hasAllScopes(s.resolveScopes(r.Context(), k), []string{"read:health"}) {
			httpx.Error(w, http.StatusForbidden, "FORBIDDEN_SCOPE")
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{
			"enabled":          true,
			"contractVersion":  s.catalog.ContractVersion,
			"visibleToolCount": len(s.visibleTools(r.Context(), k)),
			"transports":       []string{"streamable-http", "sse-alias"},
		})
	}))
}

// MCPServer returns the underlying go-sdk *mcp.Server.
func (s *Server) MCPServer() *mcp.Server {
	return s.mcpServer
}

func (s *Server) toolHandlers() map[string]mcp.ToolHandlerFor[map[string]any, any] {
	return map[string]mcp.ToolHandlerFor[map[string]any, any]{
		"omniroute_tool_search":                    s.handleToolSearch,
		"omniroute_get_health":                     s.handleGetHealth,
		"omniroute_list_combos":                    s.handleListCombos,
		"omniroute_get_combo_metrics":              s.handleGetComboMetrics,
		"omniroute_switch_combo":                   s.handleSwitchCombo,
		"omniroute_create_combo":                   s.handleCreateCombo,
		"omniroute_check_quota":                    s.handleCheckQuota,
		"omniroute_route_request":                  s.handleRouteRequest,
		"omniroute_cost_report":                    s.handleCostReport,
		"omniroute_list_models_catalog":            s.handleListModelsCatalog,
		"omniroute_simulate_route":                 s.handleSimulateRoute,
		"omniroute_set_budget_guard":               s.handleSetBudgetGuard,
		"omniroute_set_routing_strategy":           s.handleSetRoutingStrategy,
		"omniroute_set_resilience_profile":         s.handleSetResilienceProfile,
		"omniroute_test_combo":                     s.handleTestCombo,
		"omniroute_get_provider_metrics":           s.handleGetProviderMetrics,
		"omniroute_best_combo_for_task":            s.handleBestComboForTask,
		"omniroute_explain_route":                  s.handleExplainRoute,
		"omniroute_pick_fastest_model":             s.handlePickFastestModel,
		"omniroute_get_session_snapshot":           s.handleGetSessionSnapshot,
		"omniroute_cache_stats":                    s.handleCacheStats,
		"omniroute_cache_flush":                    s.handleCacheFlush,
		"omniroute_compression_status":             s.handleCompressionStatus,
		"omniroute_compression_configure":          s.handleCompressionConfigure,
		"omniroute_set_compression_engine":         s.handleSetCompressionEngine,
		"omniroute_list_compression_combos":        s.handleListCompressionCombos,
		"omniroute_compression_combo_stats":        s.handleCompressionComboStats,
		"omniroute_ccr_retrieve":                   s.handleCCRRetrieve,
		"omniroute_ccr_stats":                      s.handleCCRStats,
		"omniroute_list_compression_engines":       s.handleListCompressionEngines,
		"omniroute_get_compression_engine":         s.handleGetCompressionEngine,
		"omniroute_update_compression_engine":      s.handleUpdateCompressionEngine,
		"omniroute_list_compression_rules":         s.handleListCompressionRules,
		"omniroute_list_compression_language_packs": s.handleListCompressionLanguagePacks,
		"omniroute_compression_preview":            s.handleCompressionPreview,
		"omniroute_compression_compare":            s.handleCompressionCompare,
		"omniroute_agent_skills_list":              s.handleAgentSkillsList,
		"omniroute_agent_skills_get":               s.handleAgentSkillsGet,
		"omniroute_agent_skills_coverage":          s.handleAgentSkillsCoverage,
		"obsidian_check_status":                    s.handleObsidianCheckStatus,
		"obsidian_search_simple":                   s.handleObsidianSearchSimple,
		"obsidian_read_note":                       s.handleObsidianReadNote,
		"obsidian_list_vault":                      s.handleObsidianListVault,
		"obsidian_get_active_file":                 s.handleObsidianGetActiveFile,
	}
}
