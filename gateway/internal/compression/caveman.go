package compression

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/JuliusBrussee/caveman/engine/trim2"
	"zroute/gateway/internal/httpx"
)

func (d Dispatcher) applyCaveman(ctx context.Context, r Request) Result {
	result := Result{Body: append([]byte(nil), r.Body...), Outcome: "SKIPPED_POLICY"}

	profile := strings.ToLower(strings.TrimSpace(r.Profile))
	if profile == "" {
		profile = "adaptive_safe"
	}
	// Profile gate: caveman trim2 is only active under balanced or aggressive.
	if profile != "balanced" && profile != "aggressive" {
		return result
	}

	if r.ContentType == "active_source_code" || r.ContentType == "recovery_response" || r.ContentType == "frozen_prefix" {
		return result
	}
	if httpx.ValidateJSON(r.Body) != nil {
		return result
	}
	if bytes.Contains(r.Body, []byte(`"cache_control"`)) || bytes.Contains(r.Body, []byte(`"frozen"`)) {
		return result
	}

	var body map[string]json.RawMessage
	if json.Unmarshal(r.Body, &body) != nil {
		return result
	}
	var messages []json.RawMessage
	if json.Unmarshal(body["messages"], &messages) != nil || len(messages) == 0 {
		return result
	}

	// Recovery gate (ADR-018): must be ready before any lossy trim2 execution.
	if d.Recovery == nil || r.Tenant == "" || r.Session == "" || !d.Recovery.Ready(ctx) {
		return result
	}

	// Extract query from the latest user message.
	query := ""
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		var m map[string]json.RawMessage
		if json.Unmarshal(messages[i], &m) != nil {
			continue
		}
		var role, text string
		_ = json.Unmarshal(m["role"], &role)
		if role == "user" && json.Unmarshal(m["content"], &text) == nil && strings.TrimSpace(text) != "" {
			query = text
			lastUserIdx = i
			break
		}
	}
	if strings.TrimSpace(query) == "" {
		query = "relevant context"
	}

	point := trim2.DefaultPoint
	if profile == "aggressive" {
		point = "aggressive"
	}

	changed := false
	for index, raw := range messages {
		var message map[string]json.RawMessage
		if json.Unmarshal(raw, &message) != nil {
			return result
		}
		var role, text string
		_ = json.Unmarshal(message["role"], &role)
		if role != "tool" && role != "user" {
			continue
		}
		// Do not compress the short final user query itself when a tool block exists.
		if role == "user" && index == lastUserIdx && len(messages) > 1 {
			continue
		}
		if json.Unmarshal(message["content"], &text) != nil || text == "" {
			continue
		}
		if hasProtectedContent(raw, text) {
			continue
		}

		// Save original to recovery store BEFORE calling trim2.Compress (ADR-018).
		ref, err := d.Recovery.Save(ctx, r.Tenant, r.Session, []byte(text))
		if err != nil {
			result.Outcome = "PASSTHROUGH_ERROR"
			return result
		}
		result.Reference = ref

		res := trim2.Compress(text, query, trim2.Options{Point: point})
		if res.Unchanged || res.Output == "" || len(res.Output) >= len(text) {
			continue
		}

		message["content"], _ = json.Marshal(res.Output)
		messages[index], _ = json.Marshal(message)
		changed = true
	}

	if !changed {
		return result
	}
	body["messages"], _ = json.Marshal(messages)
	out, _ := json.Marshal(body)
	if len(out) >= len(r.Body) {
		return result
	}
	result.Body = out
	result.Outcome = "APPLIED"
	return result
}

func hasProtectedContent(raw json.RawMessage, text string) bool {
	if bytes.Contains(raw, []byte(`"thinking"`)) || bytes.Contains(raw, []byte(`"reasoning_signature"`)) || bytes.Contains(raw, []byte(`"tool_calls"`)) {
		return true
	}
	if strings.Contains(text, "```") {
		return true
	}
	for _, anchor := range []string{"@@ ", "<<<<<<<", "=======", ">>>>>>>", "\n--- ", "\n+++ "} {
		if strings.Contains(text, anchor) {
			return true
		}
	}
	if strings.HasPrefix(text, "--- ") || strings.HasPrefix(text, "+++ ") {
		return true
	}
	return false
}
