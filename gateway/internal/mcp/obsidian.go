package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) obsidianClient() (string, string, *http.Client) {
	baseURL := strings.TrimRight(s.opts.ObsidianURL, "/")
	token := s.opts.ObsidianToken
	timeout := 3 * time.Second
	if s.opts.ObsidianTimeout > 0 && s.opts.ObsidianTimeout < timeout {
		timeout = s.opts.ObsidianTimeout
	}
	return baseURL, token, &http.Client{Timeout: timeout}
}

func normalizeVaultPath(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if strings.ContainsRune(raw, 0) || strings.Contains(raw, "\\") || strings.HasPrefix(raw, "/") {
		return "", errors.New("invalid vault path")
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", errors.New("path traversal not allowed")
	}
	return cleaned, nil
}

func (s *Server) obsidianDo(ctx context.Context, method, reqPath string, accept string) (int, []byte, error) {
	baseURL, token, client := s.obsidianClient()
	if baseURL == "" {
		return 0, nil, errors.New("obsidian URL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+reqPath, nil)
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

func (s *Server) handleObsidianCheckStatus(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	status, body, err := s.obsidianDo(ctx, http.MethodGet, "/", "application/json")
	if err != nil {
		return nil, map[string]any{
			"reachable":     false,
			"authenticated": false,
			"vault":         nil,
		}, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, map[string]any{
			"reachable":     true,
			"authenticated": false,
			"vault":         nil,
		}, nil
	}
	if status < 200 || status >= 300 {
		return nil, map[string]any{
			"reachable":     false,
			"authenticated": false,
			"vault":         nil,
		}, nil
	}
	var parsed map[string]any
	_ = json.Unmarshal(body, &parsed)
	var vault any
	if v, ok := parsed["vault"]; ok {
		vault = v
	} else if sname, ok := parsed["service"]; ok {
		vault = sname
	}
	authenticated := true
	if authFlag, ok := parsed["authenticated"].(bool); ok {
		authenticated = authFlag
	}
	return nil, map[string]any{
		"reachable":     true,
		"authenticated": authenticated,
		"vault":         vault,
	}, nil
}

func (s *Server) handleObsidianSearchSimple(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	query, _ := args["query"].(string)
	qPath := "/search/simple/?query=" + url.QueryEscape(query)
	if ctxLen, ok := floatArg(args, "contextLength"); ok {
		qPath += "&contextLength=" + itoa(int(ctxLen))
	}
	status, body, err := s.obsidianDo(ctx, http.MethodPost, qPath, "application/json")
	if err != nil || status >= 500 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian vault is unreachable"), nil, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return toolErrorResult(ctx, "UNAUTHORIZED", "Obsidian vault authentication failed"), nil, nil
	}
	if status < 200 || status >= 300 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian search failed"), nil, nil
	}
	var rawMatches []map[string]any
	if err := json.Unmarshal(body, &rawMatches); err != nil {
		rawMatches = []map[string]any{}
	}
	matches := make([]map[string]any, 0, len(rawMatches))
	for _, m := range rawMatches {
		fn, _ := m["filename"].(string)
		snippets := make([]string, 0)
		if ms, ok := m["matches"].([]any); ok {
			for _, item := range ms {
				if first, ok := item.(map[string]any); ok {
					if ctxStr, ok := first["context"].(string); ok && ctxStr != "" {
						snippets = append(snippets, ctxStr)
					}
				}
			}
		}
		matches = append(matches, map[string]any{
			"path":     fn,
			"snippets": snippets,
		})
	}
	return nil, map[string]any{"matches": matches}, nil
}

func (s *Server) handleObsidianReadNote(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	rawPath, _ := args["path"].(string)
	clean, err := normalizeVaultPath(rawPath)
	if err != nil || clean == "" {
		return toolErrorResult(ctx, "INVALID_ARGUMENT", "Invalid vault path"), nil, nil
	}
	status, body, err := s.obsidianDo(ctx, http.MethodGet, "/vault/"+escapePathSegments(clean), "text/markdown")
	if err != nil || status >= 500 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian vault is unreachable"), nil, nil
	}
	if status == http.StatusNotFound {
		return toolErrorResult(ctx, "NOT_FOUND", "Note not found"), nil, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return toolErrorResult(ctx, "UNAUTHORIZED", "Obsidian vault authentication failed"), nil, nil
	}
	if status < 200 || status >= 300 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian read failed"), nil, nil
	}
	return nil, map[string]any{
		"path":    clean,
		"content": string(body),
	}, nil
}

func (s *Server) handleObsidianListVault(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
	rawPath, _ := args["path"].(string)
	clean, err := normalizeVaultPath(rawPath)
	if err != nil {
		return toolErrorResult(ctx, "INVALID_ARGUMENT", "Invalid vault path"), nil, nil
	}
	reqPath := "/vault/"
	if clean != "" {
		reqPath = "/vault/" + escapePathSegments(clean) + "/"
	}
	status, body, err := s.obsidianDo(ctx, http.MethodGet, reqPath, "application/json")
	if err != nil || status >= 500 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian vault is unreachable"), nil, nil
	}
	if status == http.StatusNotFound {
		return toolErrorResult(ctx, "NOT_FOUND", "Directory not found"), nil, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return toolErrorResult(ctx, "UNAUTHORIZED", "Obsidian vault authentication failed"), nil, nil
	}
	if status < 200 || status >= 300 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian list failed"), nil, nil
	}
	var parsed struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		parsed.Files = []string{}
	}
	entries := make([]map[string]any, 0, len(parsed.Files))
	for _, f := range parsed.Files {
		typ := "file"
		p := f
		if strings.HasSuffix(f, "/") {
			typ = "directory"
			p = strings.TrimSuffix(f, "/")
		}
		if clean != "" && !strings.HasPrefix(p, clean+"/") {
			p = clean + "/" + p
		}
		entries = append(entries, map[string]any{"path": p, "type": typ})
	}
	return nil, map[string]any{"entries": entries}, nil
}

func (s *Server) handleObsidianGetActiveFile(ctx context.Context, _ *mcp.CallToolRequest, _ map[string]any) (*mcp.CallToolResult, any, error) {
	status, body, err := s.obsidianDo(ctx, http.MethodGet, "/active/", "application/vnd.olrapi.note+json")
	if err != nil || status >= 500 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian vault is unreachable"), nil, nil
	}
	if status == http.StatusNotFound {
		return nil, map[string]any{"file": nil}, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return toolErrorResult(ctx, "UNAUTHORIZED", "Obsidian vault authentication failed"), nil, nil
	}
	if status < 200 || status >= 300 {
		return toolErrorResult(ctx, "DEPENDENCY_UNAVAILABLE", "Obsidian active file read failed"), nil, nil
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, map[string]any{
			"file": map[string]any{"path": "", "content": string(body)},
		}, nil
	}
	filePath, _ := parsed["path"].(string)
	content, _ := parsed["content"].(string)
	return nil, map[string]any{
		"file": map[string]any{"path": filePath, "content": content},
	}, nil
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}
