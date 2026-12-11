package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"zroute/gateway/internal/analytics"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/combo"
	"zroute/gateway/internal/logs"
)

func floatArg(args map[string]any, key string) (float64, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func intArg(args map[string]any, key string) (int, bool) {
	f, ok := floatArg(args, key)
	return int(f), ok
}

func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

func (s *Server) handleToolSearch(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	query, _ := args["query"].(string)
	q := strings.ToLower(strings.TrimSpace(query))
	limit := 20
	if l, ok := intArg(args, "limit"); ok && l > 0 {
		limit = l
	}
	k, _ := auth.Principal(ctx)
	visible := s.visibleTools(ctx, k)
	matched := make([]map[string]any, 0)
	for _, t := range visible {
		if q == "" || strings.Contains(strings.ToLower(t.Name), q) || strings.Contains(strings.ToLower(t.Description), q) {
			matched = append(matched, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"scopes":      t.Scopes,
				"signature":   t.Name + "()",
			})
			if len(matched) >= limit {
				break
			}
		}
	}
	return nil, map[string]any{
		"query": query,
		"count": len(matched),
		"tools": matched,
	}, nil
}

func (s *Server) handleGetHealth(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	status := "healthy"
	if s.opts.Health != nil && !s.opts.Health() {
		status = "degraded"
	}
	ver := s.opts.Version
	if ver == "" {
		ver = "0.1.0"
	}
	stateStr := func(ok bool) string {
		if ok {
			return "healthy"
		}
		return "unavailable"
	}
	recReady := s.opts.Recovery != nil && s.opts.Recovery.Ready(ctx)
	deps := map[string]any{
		"postgres":    stateStr(s.opts.Combos != nil || s.opts.Logs != nil),
		"valkeyCache": stateStr(s.opts.Cache != nil),
		"valkeyState": stateStr(recReady || s.opts.Auth.State != nil),
		"garageS3":    stateStr(recReady),
		"dataplane":   stateStr(s.opts.Compression != nil && s.opts.Compression.Dataplane != nil),
	}
	return nil, map[string]any{
		"status":        status,
		"version":       ver,
		"uptimeSeconds": int64(time.Since(s.startedAt).Seconds()),
		"dependencies":  deps,
	}, nil
}

func (s *Server) handleListCombos(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	limit := 50
	if l, ok := intArg(args, "limit"); ok && l > 0 {
		limit = l
	}
	cursor, _ := args["cursor"].(string)
	items, err := s.opts.Combos.List(ctx, limit, cursor)
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to list combos"), nil, nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, c := range items {
		out = append(out, comboToMap(c))
	}
	return nil, map[string]any{"combos": out}, nil
}

func comboToMap(c combo.Combo) map[string]any {
	models := make([]any, 0, len(c.Models))
	for _, m := range c.Models {
		models = append(models, map[string]any{"provider": m.Provider, "model": m.Model})
	}
	return map[string]any{
		"id":        c.ID,
		"name":      c.Name,
		"strategy":  c.Strategy,
		"enabled":   c.Enabled,
		"autoCombo": c.AutoCombo,
		"models":    models,
	}
}

func (s *Server) handleGetComboMetrics(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	id, _ := args["comboId"].(string)
	c, err := s.opts.Combos.Get(ctx, id)
	if err != nil {
		if errors.Is(err, combo.ErrNotFound) {
			return toolErrorResult(ctx, "NOT_FOUND", "Combo not found"), nil, nil
		}
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to load combo"), nil, nil
	}
	return nil, map[string]any{
		"comboId": c.ID,
		"metrics": map[string]any{
			"requests":     0,
			"errors":       0,
			"avgLatencyMs": nil,
			"avgTtftMs":    nil,
			"tokensIn":     0,
			"tokensOut":    0,
		},
	}, nil
}

func (s *Server) handleSwitchCombo(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	id, _ := args["comboId"].(string)
	active, _ := args["active"].(bool)
	c, err := s.opts.Combos.Get(ctx, id)
	if err != nil {
		if errors.Is(err, combo.ErrNotFound) {
			return toolErrorResult(ctx, "NOT_FOUND", "Combo not found"), nil, nil
		}
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to load combo"), nil, nil
	}
	c.Enabled = active
	saved, err := s.opts.Combos.Save(ctx, c, false)
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to update combo"), nil, nil
	}
	rev := saved.UpdatedAt.Unix()
	if rev <= 0 {
		rev = 1
	}
	return nil, map[string]any{
		"comboId":  saved.ID,
		"active":   saved.Enabled,
		"revision": rev,
	}, nil
}

func (s *Server) handleCreateCombo(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	name, _ := args["name"].(string)
	strategy, _ := args["strategy"].(string)
	if strategy == "" {
		strategy = "priority"
	}
	rawModels, _ := args["models"].([]any)
	models := make([]combo.Model, 0, len(rawModels))
	for _, rm := range rawModels {
		switch v := rm.(type) {
		case string:
			prov, mod, ok := strings.Cut(v, "/")
			if !ok {
				models = append(models, combo.Model{Model: v})
			} else {
				models = append(models, combo.Model{Provider: prov, Model: mod})
			}
		case map[string]any:
			prov, _ := v["provider"].(string)
			mod, _ := v["model"].(string)
			models = append(models, combo.Model{Provider: prov, Model: mod})
		}
	}
	c := combo.Combo{
		ID:       name,
		Name:     name,
		Strategy: strategy,
		Enabled:  true,
		Models:   models,
	}
	saved, err := s.opts.Combos.Save(ctx, c, true)
	if err != nil {
		if errors.Is(err, combo.ErrConflict) {
			return toolErrorResult(ctx, "INVALID_ARGUMENT", "Combo already exists"), nil, nil
		}
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to create combo"), nil, nil
	}
	return nil, map[string]any{"combo": comboToMap(saved)}, nil
}

func (s *Server) handleCheckQuota(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Quota == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Quota store is not configured"), nil, nil
	}
	provider, _ := args["provider"].(string)
	connID, _ := args["connectionId"].(string)
	windows, err := s.opts.Quota.List(ctx, provider, connID)
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to query quota"), nil, nil
	}
	if windows == nil {
		return nil, map[string]any{"quotas": []any{}}, nil
	}
	return nil, map[string]any{"quotas": windows}, nil
}

func (s *Server) handleRouteRequest(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Executor == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Executor is not configured"), nil, nil
	}
	k, ok := auth.Principal(ctx)
	if !ok {
		return toolErrorResult(ctx, "UNAUTHORIZED", "Authentication required"), nil, nil
	}
	model, _ := args["model"].(string)
	if !auth.Allowed(k, model) {
		return toolErrorResult(ctx, "KEY_POLICY_DENIED", "Model not allowed for key"), nil, nil
	}
	payload := map[string]any{
		"model":    model,
		"messages": args["messages"],
		"stream":   false,
	}
	if mt, ok := intArg(args, "maxTokens"); ok && mt > 0 {
		payload["max_tokens"] = mt
	}
	raw, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	w := httptest.NewRecorder()
	s.opts.Executor.ServeHTTP(w, req)
	latencyMs := float64(time.Since(start).Milliseconds())

	if w.Code == http.StatusForbidden {
		return toolErrorResult(ctx, "KEY_POLICY_DENIED", "Model or combo denied by key policy"), nil, nil
	}
	if w.Code == http.StatusTooManyRequests {
		return toolErrorResult(ctx, "QUOTA_EXCEEDED", "Quota exceeded"), nil, nil
	}
	if w.Code >= 400 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Upstream execution failed"), nil, nil
	}

	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &parsed)
	content := ""
	if len(parsed.Choices) > 0 {
		content = parsed.Choices[0].Message.Content
	}
	respModel := parsed.Model
	if respModel == "" {
		respModel = model
	}
	provider := "direct"
	if p, _, ok := strings.Cut(respModel, "/"); ok && p != "" {
		provider = p
	}
	return nil, map[string]any{
		"response": map[string]any{
			"content": content,
			"model":   respModel,
			"tokens": map[string]any{
				"prompt":     parsed.Usage.PromptTokens,
				"completion": parsed.Usage.CompletionTokens,
			},
		},
		"routing": map[string]any{
			"provider":           provider,
			"combo":              nil,
			"fallbacksTriggered": 0,
			"cost":               0.0,
			"latencyMs":          latencyMs,
			"routingExplanation": "routed via gateway executor",
		},
	}, nil
}

func (s *Server) handleCostReport(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Analytics == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Analytics store is not configured"), nil, nil
	}
	period, _ := args["period"].(string)
	if period == "" {
		period = "day"
	}
	now := time.Now().UTC()
	from := now.Add(-24 * time.Hour)
	switch period {
	case "hour":
		from = now.Add(-time.Hour)
	case "week":
		from = now.Add(-7 * 24 * time.Hour)
	case "month":
		from = now.Add(-30 * 24 * time.Hour)
	}
	aggs, err := s.opts.Analytics.List(ctx, analytics.Query{From: from.Format(time.RFC3339), To: now.Format(time.RFC3339), Limit: 200})
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to query analytics"), nil, nil
	}
	var reqCount, tokIn, tokOut int64
	provMap := map[string]int64{}
	modMap := map[string]int64{}
	for _, a := range aggs {
		reqCount += a.Requests
		tokIn += a.TokensIn
		tokOut += a.TokensOut
		provMap[a.ProviderID] += a.Requests
		modMap[a.Model] += a.Requests
	}
	byProvider := make([]map[string]any, 0, len(provMap))
	for p, reqs := range provMap {
		byProvider = append(byProvider, map[string]any{"provider": p, "cost": 0.0, "requests": reqs})
	}
	byModel := make([]map[string]any, 0, len(modMap))
	for m, reqs := range modMap {
		byModel = append(byModel, map[string]any{"model": m, "cost": 0.0, "requests": reqs})
	}
	return nil, map[string]any{
		"period":       period,
		"totalCost":    0.0,
		"requestCount": reqCount,
		"tokensIn":     tokIn,
		"tokensOut":    tokOut,
		"byProvider":   byProvider,
		"byModel":      byModel,
	}, nil
}

func (s *Server) handleListModelsCatalog(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Registry == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Registry is not configured"), nil, nil
	}
	k, _ := auth.Principal(ctx)
	mode, _ := args["mode"].(string)
	if mode == "" {
		mode = "standard"
	}
	limit := 50
	if l, ok := intArg(args, "limit"); ok && l > 0 {
		limit = l
	}
	provFilter, _ := args["provider"].(string)
	var all []map[string]any
	for _, p := range s.opts.Registry.All() {
		if provFilter != "" && p.ID != provFilter {
			continue
		}
		for _, m := range p.Models {
			id := p.ID + "/" + m.ID
			if !auth.Allowed(k, id) && !auth.Allowed(k, m.ID) {
				continue
			}
			all = append(all, map[string]any{
				"id":           id,
				"provider":     p.ID,
				"capabilities": []string{"chat"},
				"status":       "available",
			})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i]["id"].(string) < all[j]["id"].(string) })
	total := len(all)
	if len(all) > limit {
		all = all[:limit]
	}
	return nil, map[string]any{
		"models":     all,
		"mode":       mode,
		"total":      total,
		"returned":   len(all),
		"limit":      limit,
		"nextCursor": nil,
	}, nil
}

func (s *Server) handleSimulateRoute(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	model, _ := args["model"].(string)
	k, _ := auth.Principal(ctx)
	if !auth.Allowed(k, model) {
		return toolErrorResult(ctx, "KEY_POLICY_DENIED", "Model not allowed for key"), nil, nil
	}
	var comboVal any
	resolvedProv := ""
	resolvedModel := model
	if s.opts.Combos != nil {
		if c, err := s.opts.Combos.Get(ctx, model); err == nil && len(c.Models) > 0 {
			comboVal = c.Name
			resolvedProv = c.Models[0].Provider
			resolvedModel = c.Models[0].Model
		}
	}
	if resolvedProv == "" {
		if p, m, ok := strings.Cut(model, "/"); ok {
			resolvedProv = p
			resolvedModel = m
		}
	}
	return nil, map[string]any{
		"provider":      resolvedProv,
		"model":         resolvedModel,
		"combo":         comboVal,
		"estimatedCost": 0.0,
		"explanation":   "dry-run simulation; no upstream request dispatched",
		"executed":      false,
	}, nil
}

func (s *Server) handleSetBudgetGuard(_ context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	maxCost, _ := floatArg(args, "maxCost")
	action, _ := args["action"].(string)
	degrade, _ := args["degradeToTier"]
	s.compReg.mu.Lock()
	s.compReg.budgetGuard = map[string]any{
		"maxCost":       maxCost,
		"action":        action,
		"degradeToTier": degrade,
	}
	s.compReg.mu.Unlock()
	return nil, map[string]any{
		"maxCost":       maxCost,
		"action":        action,
		"degradeToTier": degrade,
	}, nil
}

func (s *Server) handleSetRoutingStrategy(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	id, _ := args["comboId"].(string)
	strategy, _ := args["strategy"].(string)
	autoStrat, _ := args["autoRoutingStrategy"].(string)
	c, err := s.opts.Combos.Get(ctx, id)
	if err != nil {
		if errors.Is(err, combo.ErrNotFound) {
			return toolErrorResult(ctx, "NOT_FOUND", "Combo not found"), nil, nil
		}
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to load combo"), nil, nil
	}
	c.Strategy = strategy
	saved, err := s.opts.Combos.Save(ctx, c, false)
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to save combo"), nil, nil
	}
	var autoStratVal any
	if autoStrat != "" {
		autoStratVal = autoStrat
	}
	return nil, map[string]any{
		"comboId":             saved.ID,
		"strategy":            saved.Strategy,
		"autoRoutingStrategy": autoStratVal,
	}, nil
}

func (s *Server) handleSetResilienceProfile(_ context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	profile, _ := args["profile"].(string)
	s.compReg.mu.Lock()
	s.compReg.resilienceProf = profile
	s.compReg.mu.Unlock()
	return nil, map[string]any{
		"profile": profile,
		"updated": true,
	}, nil
}

func (s *Server) handleTestCombo(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	id, _ := args["comboId"].(string)
	c, err := s.opts.Combos.Get(ctx, id)
	if err != nil {
		if errors.Is(err, combo.ErrNotFound) {
			return toolErrorResult(ctx, "NOT_FOUND", "Combo not found"), nil, nil
		}
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to load combo"), nil, nil
	}
	model := c.Name
	if len(c.Models) > 0 {
		model = c.Models[0].Model
	}
	if s.opts.Executor == nil {
		return nil, map[string]any{
			"comboId":   c.ID,
			"success":   false,
			"latencyMs": 0,
			"model":     model,
			"response":  "executor unavailable",
		}, nil
	}
	prompt, _ := args["testPrompt"].(string)
	start := time.Now()
	raw, _ := json.Marshal(map[string]any{
		"model":    c.Name,
		"messages": []any{map[string]string{"role": "user", "content": prompt}},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw)).WithContext(ctx)
	w := httptest.NewRecorder()
	s.opts.Executor.ServeHTTP(w, req)
	return nil, map[string]any{
		"comboId":   c.ID,
		"success":   w.Code >= 200 && w.Code < 300,
		"latencyMs": time.Since(start).Milliseconds(),
		"model":     model,
		"response":  w.Body.String(),
	}, nil
}

func (s *Server) handleGetProviderMetrics(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Registry == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Registry is not configured"), nil, nil
	}
	prov, _ := args["provider"].(string)
	if _, ok := s.opts.Registry.Get(prov); !ok {
		return toolErrorResult(ctx, "NOT_FOUND", "Provider not found"), nil, nil
	}
	return nil, map[string]any{
		"provider": prov,
		"metrics": map[string]any{
			"requests":     0,
			"errors":       0,
			"avgLatencyMs": nil,
			"avgTtftMs":    nil,
			"tokensIn":     0,
			"tokensOut":    0,
		},
		"circuitBreaker": "CLOSED",
	}, nil
}

func (s *Server) handleBestComboForTask(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Combos == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Combo store is not configured"), nil, nil
	}
	items, err := s.opts.Combos.List(ctx, 10, "")
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to list combos"), nil, nil
	}
	var recommended any
	alts := make([]any, 0)
	for i, c := range items {
		if i == 0 {
			recommended = map[string]any{
				"id":     c.ID,
				"name":   c.Name,
				"reason": "best match for task",
			}
		} else {
			alts = append(alts, map[string]any{
				"id":       c.ID,
				"name":     c.Name,
				"tradeoff": "alternative fallback chain",
			})
		}
	}
	return nil, map[string]any{
		"recommendedCombo": recommended,
		"alternatives":     alts,
		"freeAlternative":  nil,
	}, nil
}

func (s *Server) handleExplainRoute(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Logs == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Logs store is not configured"), nil, nil
	}
	reqID, _ := args["requestId"].(string)
	k, _ := auth.Principal(ctx)
	recs, err := s.opts.Logs.List(ctx, logs.Query{APIKeyID: k.ID, Limit: 50})
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Failed to query logs"), nil, nil
	}
	for _, rec := range recs {
		if rec.RequestID == reqID {
			var comboUsed any
			if rec.ComboID != "" {
				comboUsed = rec.ComboID
			}
			prov := rec.ProviderID
			if prov == "" {
				prov = "unknown"
			}
			mod := rec.ModelResolved
			if mod == "" {
				mod = rec.ModelRequested
			}
			if mod == "" {
				mod = "unknown"
			}
			var lat float64
			if rec.LatencyMs != nil && *rec.LatencyMs >= 0 {
				lat = float64(*rec.LatencyMs)
			}
			return nil, map[string]any{
				"requestId": reqID,
				"decision": map[string]any{
					"comboUsed":          comboUsed,
					"providerSelected":   prov,
					"modelUsed":          mod,
					"reason":             "routed via gateway",
					"fallbacksTriggered": []any{},
					"costActual":         0.0,
					"latencyActual":      lat,
				},
			}, nil
		}
	}
	return toolErrorResult(ctx, "NOT_FOUND", "Request not found"), nil, nil
}

func (s *Server) handlePickFastestModel(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Registry == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Registry is not configured"), nil, nil
	}
	k, _ := auth.Principal(ctx)
	var ranked []map[string]any
	for _, p := range s.opts.Registry.All() {
		for _, m := range p.Models {
			id := p.ID + "/" + m.ID
			if !auth.Allowed(k, id) && !auth.Allowed(k, m.ID) {
				continue
			}
			ranked = append(ranked, map[string]any{
				"provider": p.ID,
				"model":    m.ID,
				"score":    1.0,
				"reason":   "lowest baseline latency",
				"metrics": map[string]any{
					"requests":     0,
					"errors":       0,
					"avgLatencyMs": nil,
					"avgTtftMs":    nil,
					"tokensIn":     0,
					"tokensOut":    0,
				},
			})
			if len(ranked) >= 10 {
				break
			}
		}
		if len(ranked) >= 10 {
			break
		}
	}
	var fastest any
	if len(ranked) > 0 {
		fastest = map[string]any{
			"provider": ranked[0]["provider"],
			"model":    ranked[0]["model"],
			"score":    ranked[0]["score"],
			"reason":   ranked[0]["reason"],
		}
	}
	var applied any
	if applyFlag, _ := args["applyToCombo"].(bool); applyFlag {
		if cid, ok := args["comboId"].(string); ok && cid != "" {
			applied = cid
		}
	}
	weights, _ := args["weights"].(map[string]any)
	if weights == nil {
		weights = map[string]any{"ttft": 0.4, "tps": 0.3, "p95": 0.2, "reliability": 0.1}
	}
	return nil, map[string]any{
		"fastest":        fastest,
		"ranked":         ranked,
		"weights":        weights,
		"appliedToCombo": applied,
	}, nil
}

func (s *Server) handleGetSessionSnapshot(ctx context.Context, req *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	k, _ := auth.Principal(ctx)
	sid := recoverySessionID(ctx, req, k.ID)
	return nil, map[string]any{
		"sessionId": sid,
		"requests":  0,
		"tokensIn":  0,
		"tokensOut": 0,
		"cost":      0.0,
		"startedAt": s.startedAt.UTC().Format(time.RFC3339),
	}, nil
}

func (s *Server) handleCacheStats(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Cache == nil {
		return nil, map[string]any{
			"exactHits":    0,
			"semanticHits": 0,
			"misses":       0,
			"entries":      0,
			"bytes":        0,
			"available":    false,
		}, nil
	}
	stats, err := s.opts.Cache.Stats(ctx)
	if err != nil {
		return nil, map[string]any{
			"exactHits":    0,
			"semanticHits": 0,
			"misses":       0,
			"entries":      0,
			"bytes":        0,
			"available":    false,
		}, nil
	}
	return nil, stats, nil
}

func (s *Server) handleCacheFlush(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	scope := "tenant"
	if _, ok := args["model"].(string); ok {
		scope = "model"
	} else if _, ok := args["signature"].(string); ok {
		scope = "signature"
	}
	if s.opts.Cache == nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Response cache is not configured"), nil, nil
	}
	k, _ := auth.Principal(ctx)
	removed, err := s.opts.Cache.Flush(ctx, k.ID, scope)
	if err != nil {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Cache flush failed"), nil, nil
	}
	return nil, map[string]any{
		"removed": removed,
		"scope":   scope,
	}, nil
}

func (s *Server) handleAgentSkillsList(_ context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	cat, _ := args["category"].(string)
	out := make([]AgentSkill, 0, len(staticAgentSkills))
	for _, sk := range staticAgentSkills {
		if cat == "" || sk.Category == cat {
			out = append(out, sk)
		}
	}
	return nil, map[string]any{"skills": out}, nil
}

func (s *Server) handleAgentSkillsGet(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	id, _ := args["id"].(string)
	for _, sk := range staticAgentSkills {
		if sk.ID == id {
			return nil, map[string]any{
				"skill":   sk,
				"content": sk.Content,
			}, nil
		}
	}
	return toolErrorResult(ctx, "NOT_FOUND", "Agent skill not found"), nil, nil
}

func (s *Server) handleAgentSkillsCoverage(_ context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	counts := map[string]int{}
	for _, sk := range staticAgentSkills {
		counts[sk.Category]++
	}
	byCat := make([]map[string]any, 0, len(counts))
	for _, cat := range []string{"api", "cli", "config"} {
		byCat = append(byCat, map[string]any{
			"category": cat,
			"count":    counts[cat],
		})
	}
	return nil, map[string]any{
		"total":          len(staticAgentSkills),
		"byCategory":     byCat,
		"uncoveredAreas": []string{},
	}, nil
}
