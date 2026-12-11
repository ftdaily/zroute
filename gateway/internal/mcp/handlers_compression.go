package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/recovery"
)

const maxCCRFullBytes = 256 * 1024

func recoverySessionID(ctx context.Context, req *mcp.CallToolRequest, tenant string) string {
	if sid := sessionIDFromContext(ctx); sid != "" {
		return sid
	}
	if req != nil && req.Session != nil {
		if sid := req.Session.ID(); sid != "" {
			return sid
		}
	}
	return tenant
}

func (s *Server) compressionSettingsMap(ctx context.Context) map[string]any {
	s.compReg.mu.RLock()
	prof := s.compReg.profile
	eng := s.compReg.defaultEngine
	s.compReg.mu.RUnlock()
	recReady := s.opts.Recovery != nil && s.opts.Recovery.Ready(ctx)
	recState := "unavailable"
	if recReady {
		recState = "healthy"
	}
	return map[string]any{
		"enabled":              eng != "off",
		"profile":              prof,
		"engine":               eng,
		"neuralEnabled":        false,
		"preserveSystemPrompt": true,
		"preserveFrozenPrefix": true,
		"recovery": map[string]any{
			"available":   recReady,
			"valkeyState": recState,
			"garageS3":    recState,
		},
	}
}

func (s *Server) handleCompressionStatus(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	return nil, map[string]any{
		"settings":            s.compressionSettingsMap(ctx),
		"requestsCompressed":  0,
		"bytesSaved":          0,
		"tokensSaved":         nil,
		"validationFallbacks": 0,
	}, nil
}

func (s *Server) handleCompressionConfigure(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if neural, ok := args["neuralEnabled"].(bool); ok && neural {
		return toolErrorResult(ctx, "INVALID_ARGUMENT", "Neural compression requires separate qualification and cannot be enabled via MCP"), nil, nil
	}
	if rtkInt, ok := args["rtkIntensity"].(string); ok && rtkInt != "" && rtkInt != "off" {
		if s.opts.Recovery == nil || !s.opts.Recovery.Ready(ctx) {
			return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store must be healthy before enabling lossy compression"), nil, nil
		}
	}
	if prof, ok := args["profile"].(string); ok && (prof == "Aggressive" || prof == "Max") {
		if s.opts.Recovery == nil || !s.opts.Recovery.Ready(ctx) {
			return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store must be healthy before enabling lossy profile"), nil, nil
		}
	}
	s.compReg.mu.Lock()
	if prof, ok := args["profile"].(string); ok && prof != "" {
		s.compReg.profile = prof
	}
	if eng, ok := args["engine"].(string); ok && eng != "" {
		s.compReg.defaultEngine = eng
	}
	s.compReg.mu.Unlock()
	return nil, map[string]any{
		"success":  true,
		"settings": s.compressionSettingsMap(ctx),
	}, nil
}

func (s *Server) handleSetCompressionEngine(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	eng, _ := args["engine"].(string)
	if eng == "" {
		eng = "off"
	}
	if eng == "caveman" || eng == "omniglyph" || eng == "codex-responses" || eng == "stacked" {
		return nil, map[string]any{
			"success":  false,
			"settings": s.compressionSettingsMap(ctx),
			"outcome":  "PASSTHROUGH_UNSUPPORTED",
		}, nil
	}
	if eng == "rtk" || eng == "session-dedup" {
		if s.opts.Recovery == nil || !s.opts.Recovery.Ready(ctx) {
			return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store must be healthy before enabling lossy engine"), nil, nil
		}
	}
	s.compReg.mu.Lock()
	s.compReg.defaultEngine = eng
	s.compReg.mu.Unlock()
	return nil, map[string]any{
		"success":  true,
		"settings": s.compressionSettingsMap(ctx),
		"outcome":  "APPLIED",
	}, nil
}

func (s *Server) handleListCompressionCombos(_ context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	s.compReg.mu.RLock()
	defer s.compReg.mu.RUnlock()
	return nil, map[string]any{"combos": s.compReg.combos}, nil
}

func (s *Server) handleCompressionComboStats(_ context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	s.compReg.mu.RLock()
	defer s.compReg.mu.RUnlock()
	stats := make([]map[string]any, 0, len(s.compReg.combos))
	for _, c := range s.compReg.combos {
		stats = append(stats, map[string]any{
			"comboId":     c["id"],
			"requests":    0,
			"bytesSaved":  0,
			"tokensSaved": nil,
			"fallbacks":   0,
		})
	}
	return nil, map[string]any{"combos": stats}, nil
}

func (s *Server) handleListCompressionEngines(_ context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	return nil, map[string]any{"engines": s.compReg.listEngines()}, nil
}

func (s *Server) handleGetCompressionEngine(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	id, _ := args["engineId"].(string)
	eng, ok := s.compReg.getEngine(id)
	if !ok {
		return toolErrorResult(ctx, "NOT_FOUND", "Compression engine not found"), nil, nil
	}
	return nil, eng, nil
}

func (s *Server) handleUpdateCompressionEngine(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	id, _ := args["engineId"].(string)
	s.compReg.mu.Lock()
	defer s.compReg.mu.Unlock()
	eng, ok := s.compReg.engines[id]
	if !ok {
		return toolErrorResult(ctx, "NOT_FOUND", "Compression engine not found"), nil, nil
	}
	if cfg, hasCfg := args["config"].(map[string]any); hasCfg {
		allowedProps, _ := eng.ConfigSchema["properties"].(map[string]any)
		for k, v := range cfg {
			if isForbiddenConfigValue(k, v) {
				return toolErrorResult(ctx, "INVALID_ARGUMENT", "Forbidden config key or value: "+k), nil, nil
			}
			if _, allowed := allowedProps[k]; !allowed {
				return toolErrorResult(ctx, "INVALID_ARGUMENT", "Unknown config property: "+k), nil, nil
			}
		}
		for k, v := range cfg {
			eng.Config[k] = v
		}
	}
	if enabled, hasEnabled := args["enabled"].(bool); hasEnabled {
		if enabled && eng.Lossy {
			if s.opts.Recovery == nil || !s.opts.Recovery.Ready(ctx) {
				return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store must be healthy before enabling lossy engine"), nil, nil
			}
		}
		if enabled && !eng.Qualified {
			return toolErrorResult(ctx, "INVALID_ARGUMENT", "Unqualified engine cannot be enabled"), nil, nil
		}
		eng.Enabled = enabled
	}
	return nil, cloneEngine(eng), nil
}

func (s *Server) handleListCompressionRules(_ context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	return nil, map[string]any{
		"engine":               "caveman",
		"implementation":       "native-go-trim2",
		"legacyRulesSupported": false,
		"rules":                []any{},
		"outcome":              "PASSTHROUGH_UNSUPPORTED",
	}, nil
}

func (s *Server) handleListCompressionLanguagePacks(_ context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	return nil, map[string]any{
		"engine":               "caveman",
		"implementation":       "native-go-trim2",
		"legacyPacksSupported": false,
		"packs":                []any{},
		"outcome":              "PASSTHROUGH_UNSUPPORTED",
	}, nil
}

func (s *Server) runCompressionCandidate(ctx context.Context, engine, text, contentType, tenant, session string) (outText, outcome, ref string) {
	if engine == "" || engine == "off" {
		return text, "SKIPPED_POLICY", ""
	}
	if engine == "caveman" || engine == "omniglyph" || engine == "codex-responses" || engine == "stacked" {
		return text, "PASSTHROUGH_UNSUPPORTED", ""
	}
	if s.opts.Compression == nil {
		return text, "PASSTHROUGH_ERROR", ""
	}
	payload, _ := json.Marshal(map[string]any{
		"messages": []any{
			map[string]string{"role": "tool", "content": text},
		},
	})
	res := s.opts.Compression.Apply(ctx, compression.Request{
		Engine:      engine,
		Body:        payload,
		Tenant:      tenant,
		Session:     session,
		ContentType: contentType,
	})
	if res.Outcome != "APPLIED" {
		return text, res.Outcome, ""
	}
	var parsed struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(res.Body, &parsed) != nil || len(parsed.Messages) != 1 {
		return text, "PASSTHROUGH_ERROR", ""
	}
	return parsed.Messages[0].Content, "APPLIED", res.Reference
}

func (s *Server) handleCompressionPreview(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	text, _ := args["text"].(string)
	contentType, _ := args["contentType"].(string)
	k, _ := auth.Principal(ctx)
	session := recoverySessionID(ctx, req, k.ID)

	pipeline := stringSliceArg(args, "pipeline")
	if len(pipeline) == 0 {
		pipeline = []string{"headroom"}
	}

	chosenText := text
	chosenEngine := pipeline[0]
	chosenOutcome := "SKIPPED_POLICY"
	chosenRef := ""

	// ADR-014: evaluate each candidate independently against the original text; accept at most one.
	for _, eng := range pipeline {
		out, outcome, ref := s.runCompressionCandidate(ctx, eng, text, contentType, k.ID, session)
		if outcome == "APPLIED" {
			chosenText = out
			chosenEngine = eng
			chosenOutcome = outcome
			chosenRef = ref
			break
		}
		if chosenOutcome == "SKIPPED_POLICY" {
			chosenEngine = eng
			chosenOutcome = outcome
		}
	}

	reason := "none"
	switch chosenOutcome {
	case "PASSTHROUGH_UNSUPPORTED":
		reason = "unsupported"
	case "PASSTHROUGH_ERROR":
		reason = "engine_error"
	case "SKIPPED_POLICY":
		if chosenEngine == "off" || chosenEngine == "" {
			reason = "off"
		} else {
			reason = "protected_content"
		}
	}
	var refVal any
	if chosenRef != "" {
		refVal = chosenRef
	}
	return nil, map[string]any{
		"originalText":      text,
		"text":              chosenText,
		"engineId":          chosenEngine,
		"outcome":           chosenOutcome,
		"reason":            reason,
		"bytesBefore":       len(text),
		"bytesAfter":        len(chosenText),
		"tokensBefore":      nil,
		"tokensAfter":       nil,
		"recoveryReference": refVal,
	}, nil
}

func (s *Server) handleCompressionCompare(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	text, _ := args["text"].(string)
	k, _ := auth.Principal(ctx)
	session := recoverySessionID(ctx, req, k.ID)

	engines := stringSliceArg(args, "engineIds")
	if len(engines) == 0 {
		engines = []string{"headroom", "lite", "rtk"}
	}

	results := make([]map[string]any, 0, len(engines))
	for _, eng := range engines {
		out, outcome, ref := s.runCompressionCandidate(ctx, eng, text, "", k.ID, session)
		reason := "none"
		switch outcome {
		case "PASSTHROUGH_UNSUPPORTED":
			reason = "unsupported"
		case "PASSTHROUGH_ERROR":
			reason = "engine_error"
		case "SKIPPED_POLICY":
			if eng == "off" || eng == "" {
				reason = "off"
			} else {
				reason = "protected_content"
			}
		}
		var refVal any
		if ref != "" {
			refVal = ref
		}
		results = append(results, map[string]any{
			"originalText":      text,
			"text":              out,
			"engineId":          eng,
			"outcome":           outcome,
			"reason":            reason,
			"bytesBefore":       len(text),
			"bytesAfter":        len(out),
			"tokensBefore":      nil,
			"tokensAfter":       nil,
			"recoveryReference": refVal,
		})
	}
	return nil, map[string]any{
		"results":        results,
		"baselineBytes":  len(text),
		"baselineTokens": nil,
	}, nil
}

func (s *Server) handleCCRRetrieve(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Recovery == nil || !s.opts.Recovery.Ready(ctx) {
		return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store is unavailable"), nil, nil
	}
	hash, _ := args["hash"].(string)
	mode, _ := args["mode"].(string)
	if mode == "" {
		mode = "full"
	}
	startLine, hasStart := intArg(args, "start")
	endLine, hasEnd := intArg(args, "end")
	if mode == "lines" {
		if hasStart && startLine < 1 {
			return toolErrorResult(ctx, "INVALID_ARGUMENT", "start must be >= 1"), nil, nil
		}
		if hasStart && hasEnd && endLine < startLine {
			return toolErrorResult(ctx, "INVALID_ARGUMENT", "end must be >= start"), nil, nil
		}
	}

	k, _ := auth.Principal(ctx)
	session := recoverySessionID(ctx, req, k.ID)
	raw, err := s.opts.Recovery.Retrieve(ctx, k.ID, session, hash)
	if err != nil {
		if errors.Is(err, recovery.ErrNotFound) || errors.Is(err, recovery.ErrCollision) {
			return toolErrorResult(ctx, "NOT_FOUND", "Recovery artifact not found"), nil, nil
		}
		if errors.Is(err, recovery.ErrUnavailable) {
			return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store is unavailable"), nil, nil
		}
		return toolErrorResult(ctx, "INVALID_ARGUMENT", "Recovery retrieval failed"), nil, nil
	}

	text := string(raw)
	allLines := strings.Split(text, "\n")
	totalLines := len(allLines)
	totalBytes := len(raw)
	expiresAt := time.Now().UTC().Add(s.opts.Recovery.TTL).Format(time.RFC3339)

	var content any
	tooLarge := false
	var suggested []string

	switch mode {
	case "stats":
		content = nil
	case "full":
		if totalBytes > maxCCRFullBytes {
			content = nil
			tooLarge = true
			suggested = []string{"head", "tail", "lines", "grep", "stats"}
		} else {
			content = text
		}
	case "head":
		n := 50
		if v, ok := intArg(args, "n"); ok && v > 0 {
			n = v
		}
		if n > totalLines {
			n = totalLines
		}
		content = strings.Join(allLines[:n], "\n")
	case "tail":
		n := 50
		if v, ok := intArg(args, "n"); ok && v > 0 {
			n = v
		}
		if n > totalLines {
			n = totalLines
		}
		content = strings.Join(allLines[totalLines-n:], "\n")
	case "lines":
		sIdx := 1
		if hasStart && startLine > 0 {
			sIdx = startLine
		}
		eIdx := totalLines
		if hasEnd && endLine < eIdx {
			eIdx = endLine
		}
		if sIdx > totalLines {
			content = ""
		} else {
			content = strings.Join(allLines[sIdx-1:eIdx], "\n")
		}
	case "grep":
		pat, _ := args["pattern"].(string)
		if pat == "" || len(pat) > 256 {
			return toolErrorResult(ctx, "INVALID_ARGUMENT", "Invalid grep pattern"), nil, nil
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return toolErrorResult(ctx, "INVALID_ARGUMENT", "Invalid regex pattern"), nil, nil
		}
		var matched []string
		for _, line := range allLines {
			if re.MatchString(line) {
				matched = append(matched, line)
				if len(matched) >= 200 {
					break
				}
			}
		}
		content = strings.Join(matched, "\n")
	default:
		return toolErrorResult(ctx, "INVALID_ARGUMENT", "Unsupported retrieval mode"), nil, nil
	}

	res := map[string]any{
		"found":     true,
		"hash":      hash,
		"content":   content,
		"mode":      mode,
		"bytes":     totalBytes,
		"lines":     totalLines,
		"expiresAt": expiresAt,
	}
	if tooLarge {
		res["tooLargeForFull"] = true
		res["suggestedModes"] = suggested
	}
	return nil, res, nil
}

func (s *Server) handleCCRStats(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	if s.opts.Recovery == nil || !s.opts.Recovery.Ready(ctx) {
		return toolErrorResult(ctx, "RECOVERY_UNAVAILABLE", "Recovery store is unavailable"), nil, nil
	}
	return nil, map[string]any{
		"entries":    0,
		"bytes":      0,
		"retrievals": 0,
		"recovery": map[string]any{
			"available":   true,
			"valkeyState": "healthy",
			"garageS3":    "healthy",
		},
	}, nil
}
