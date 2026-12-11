package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/httpx"
)

type requestIDKey struct{}
type sessionIDKey struct{}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func requestIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDKey{}).(string); ok && id != "" {
		return id
	}
	return httpx.ID()
}

func withSessionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, sessionIDKey{}, id)
}

func sessionIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(sessionIDKey{}).(string); ok && id != "" {
		return id
	}
	return ""
}

func (s *Server) resolveScopes(ctx context.Context, k auth.Key) []string {
	if s.opts.ScopeResolver != nil {
		return s.opts.ScopeResolver(ctx, k)
	}
	return k.Scopes
}

func hasAllScopes(granted, required []string) bool {
	if len(required) == 0 {
		return true
	}
	if len(granted) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(granted))
	for _, g := range granted {
		set[g] = struct{}{}
	}
	for _, req := range required {
		if _, ok := set[req]; !ok {
			return false
		}
	}
	return true
}

func (s *Server) visibleTools(ctx context.Context, k auth.Key) []ToolDef {
	scopes := s.resolveScopes(ctx, k)
	out := make([]ToolDef, 0, len(s.catalog.Tools))
	for _, t := range s.catalog.Tools {
		if hasAllScopes(scopes, t.Scopes) {
			out = append(out, t)
		}
	}
	return out
}

func toolErrorResult(ctx context.Context, code, message string) *mcp.CallToolResult {
	payload := map[string]any{
		"error": map[string]string{
			"code":      code,
			"message":   message,
			"requestId": requestIDFromContext(ctx),
		},
	}
	b, _ := json.Marshal(payload)
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: string(b)}},
		StructuredContent: payload,
	}
}

func (s *Server) scopeMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			k, ok := auth.Principal(ctx)
			switch method {
			case "tools/list":
				if !ok {
					return nil, errors.New("UNAUTHORIZED: authentication required")
				}
				res, err := next(ctx, method, req)
				if err != nil {
					return res, err
				}
				listRes, isList := res.(*mcp.ListToolsResult)
				if !isList || listRes == nil {
					return res, err
				}
				scopes := s.resolveScopes(ctx, k)
				filtered := make([]*mcp.Tool, 0, len(listRes.Tools))
				for _, t := range listRes.Tools {
					def, exists := s.catalog.ByName[t.Name]
					if exists && hasAllScopes(scopes, def.Scopes) {
						filtered = append(filtered, t)
					}
				}
				listRes.Tools = filtered
				return listRes, nil

			case "tools/call":
				if !ok {
					return toolErrorResult(ctx, "UNAUTHORIZED", "Authentication required"), nil
				}
				callReq, isCall := req.(*mcp.CallToolRequest)
				if !isCall || callReq == nil || callReq.Params == nil {
					return next(ctx, method, req)
				}
				def, exists := s.catalog.ByName[callReq.Params.Name]
				if !exists {
					return next(ctx, method, req)
				}
				scopes := s.resolveScopes(ctx, k)
				required := def.Scopes
				if callReq.Params.Name == "omniroute_pick_fastest_model" && len(callReq.Params.Arguments) > 0 {
					var args struct {
						ApplyToCombo bool `json:"applyToCombo"`
					}
					if json.Unmarshal(callReq.Params.Arguments, &args) == nil && args.ApplyToCombo {
						required = append(append([]string(nil), required...), "write:combos")
					}
				}
				if !hasAllScopes(scopes, required) {
					return toolErrorResult(ctx, "FORBIDDEN_SCOPE", "Missing required scope for tool "+callReq.Params.Name), nil
				}
				return next(ctx, method, req)

			default:
				return next(ctx, method, req)
			}
		}
	}
}

func injectRequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := withRequestID(r.Context(), w.Header().Get("X-Request-Id"))
		if sid := r.Header.Get("X-ZRoute-Session-Id"); sid != "" {
			ctx = withSessionID(ctx, sid)
		} else if sid := r.Header.Get("Mcp-Session-Id"); sid != "" {
			ctx = withSessionID(ctx, sid)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
