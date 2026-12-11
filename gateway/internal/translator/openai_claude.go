package translator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// OpenAIToClaudeRequest translates an OpenAI Chat Completions request body into Anthropic Messages format.
func OpenAIToClaudeRequest(body []byte, model string, stream bool, preserveCacheControl bool) ([]byte, error) {
	var in map[string]any
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, errors.New("invalid request JSON")
	}

	out := make(map[string]any)
	targetModel := model
	if targetModel == "" {
		targetModel, _ = in["model"].(string)
	}
	baseModel, suffixEffort := StripEffortSuffix(targetModel)
	out["model"] = baseModel
	out["stream"] = stream

	effort, _ := in["reasoning_effort"].(string)
	if effort == "" && suffixEffort != "" {
		effort = suffixEffort
	}

	maxTokens := 4096
	if mt, ok := asInt(in["max_tokens"]); ok && mt > 0 {
		maxTokens = mt
	} else if mt, ok := asInt(in["max_completion_tokens"]); ok && mt > 0 {
		maxTokens = mt
	}

	// System & developer messages + response_format instructions.
	var systemParts []string
	var systemBlocks []map[string]any
	if existingSys, ok := in["system"]; ok {
		switch s := existingSys.(type) {
		case string:
			if strings.TrimSpace(s) != "" {
				systemBlocks = append(systemBlocks, map[string]any{"type": "text", "text": s})
			}
		case []any:
			for _, item := range s {
				if m, ok := item.(map[string]any); ok {
					systemBlocks = append(systemBlocks, cloneMap(m))
				}
			}
		}
	}

	rawMsgs, _ := in["messages"].([]any)
	var convMsgs []map[string]any
	for _, rm := range rawMsgs {
		msg, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" || role == "developer" {
			txt := normalizeContentToString(msg["content"])
			if strings.TrimSpace(txt) != "" {
				systemParts = append(systemParts, txt)
			}
			continue
		}
		convMsgs = append(convMsgs, msg)
	}

	if rf, ok := in["response_format"].(map[string]any); ok {
		rfType, _ := rf["type"].(string)
		switch rfType {
		case "json_object":
			systemParts = append(systemParts, "Respond with a valid JSON object only.")
		case "json_schema":
			if js, ok := rf["json_schema"].(map[string]any); ok {
				b, _ := json.Marshal(js["schema"])
				systemParts = append(systemParts, "Respond with valid JSON matching schema: "+string(b))
			} else {
				systemParts = append(systemParts, "Respond with valid JSON matching the requested schema.")
			}
		}
	}

	if len(systemParts) > 0 {
		systemBlocks = append(systemBlocks, map[string]any{
			"type": "text",
			"text": strings.Join(systemParts, "\n"),
		})
	}
	if len(systemBlocks) > 0 {
		out["system"] = systemBlocks
	}

	// Tools unwrapping & normalization.
	var claudeTools []map[string]any
	if rawTools, ok := in["tools"].([]any); ok {
		for _, rt := range rawTools {
			tm, ok := rt.(map[string]any)
			if !ok {
				continue
			}
			if ct := unwrapOpenAIToolToClaude(tm); ct != nil {
				claudeTools = append(claudeTools, ct)
			}
		}
	}

	// Convert messages: assistant tool_calls -> tool_use, tool -> tool_result with adjacency.
	var claudeMsgs []map[string]any
	var pendingToolIDs []string
	var referencedToolNames = map[string]bool{}
	var declaredToolNames = map[string]bool{}
	for _, ct := range claudeTools {
		if n, _ := ct["name"].(string); n != "" {
			declaredToolNames[n] = true
		}
	}

	appendMsg := func(role string, blocks []map[string]any) {
		if len(blocks) == 0 {
			return
		}
		if len(claudeMsgs) > 0 && claudeMsgs[len(claudeMsgs)-1]["role"] == role && role == "user" {
			existing, _ := claudeMsgs[len(claudeMsgs)-1]["content"].([]map[string]any)
			claudeMsgs[len(claudeMsgs)-1]["content"] = append(existing, blocks...)
			return
		}
		claudeMsgs = append(claudeMsgs, map[string]any{
			"role":    role,
			"content": blocks,
		})
	}

	// Collect tool_results so we can enforce adjacency after issuing assistant turn.
	var pendingResults []map[string]any
	flushPendingResults := func() {
		if len(pendingResults) == 0 {
			return
		}
		appendMsg("user", pendingResults)
		pendingResults = nil
	}

	for _, msg := range convMsgs {
		role, _ := msg["role"].(string)
		switch role {
		case "assistant":
			flushPendingResults()
			var blocks []map[string]any

			// Handle structured content array or string.
			switch c := msg["content"].(type) {
			case string:
				if c != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": c})
				}
			case []any:
				for _, item := range c {
					bm, ok := item.(map[string]any)
					if !ok {
						continue
					}
					btype, _ := bm["type"].(string)
					switch btype {
					case "thinking":
						sig, _ := bm["signature"].(string)
						if strings.TrimSpace(sig) == "" {
							// Drop unsigned thinking blocks.
							continue
						}
						blocks = append(blocks, cloneMap(bm))
					case "redacted_thinking":
						data, _ := bm["data"].(string)
						if strings.TrimSpace(data) == "" {
							continue
						}
						blocks = append(blocks, cloneMap(bm))
					case "text":
						txt, _ := bm["text"].(string)
						if txt != "" {
							blocks = append(blocks, cloneMap(bm))
						}
					case "tool_addition":
						// Native Claude preserves inline tool_addition blocks.
						blocks = append(blocks, cloneMap(bm))
					default:
						blocks = append(blocks, cloneMap(bm))
					}
				}
			}

			// Never fabricate redacted_thinking from reasoning_content.
			if rawTCs, ok := msg["tool_calls"].([]any); ok {
				for _, rtc := range rawTCs {
					tc, ok := rtc.(map[string]any)
					if !ok {
						continue
					}
					fn, _ := tc["function"].(map[string]any)
					name, _ := fn["name"].(string)
					if name == "" {
						continue
					}
					rawID, _ := tc["id"].(string)
					id := SanitizeToolID(rawID)
					argsStr, _ := fn["arguments"].(string)
					inputObj := ParseJSONObject(argsStr)
					blocks = append(blocks, map[string]any{
						"type":  "tool_use",
						"id":    id,
						"name":  name,
						"input": inputObj,
					})
					pendingToolIDs = append(pendingToolIDs, id)
					referencedToolNames[name] = true
				}
			}
			if len(blocks) > 0 {
				claudeMsgs = append(claudeMsgs, map[string]any{
					"role":    "assistant",
					"content": blocks,
				})
			}

		case "tool":
			rawID, _ := msg["tool_call_id"].(string)
			resolvedID := SanitizeToolID(rawID)
			matched := false
			for i, pid := range pendingToolIDs {
				if pid == resolvedID {
					pendingToolIDs = append(pendingToolIDs[:i], pendingToolIDs[i+1:]...)
					matched = true
					break
				}
			}
			if !matched && rawID == "" && len(pendingToolIDs) > 0 {
				resolvedID = pendingToolIDs[0]
				pendingToolIDs = pendingToolIDs[1:]
				matched = true
			}

			contentVal := msg["content"]
			if !matched {
				// Genuine orphan tool result -> [Unpaired tool result <id>] user text.
				txt := normalizeContentToString(contentVal)
				appendMsg("user", []map[string]any{
					{"type": "text", "text": fmt.Sprintf("[Unpaired tool result %s]\n%s", resolvedID, txt)},
				})
				continue
			}

			tr := map[string]any{
				"type":        "tool_result",
				"tool_use_id": resolvedID,
				"is_error":    false,
			}
			if isErr, ok := msg["is_error"].(bool); ok {
				tr["is_error"] = isErr
			}
			if cc := hoistNestedToolResultCacheControl(contentVal); cc != nil {
				tr["cache_control"] = cc
			}
			tr["content"] = stripEmptyTextBlocks(contentVal)
			pendingResults = append(pendingResults, tr)

		default:
			flushPendingResults()
			var blocks []map[string]any
			switch c := msg["content"].(type) {
			case string:
				if c != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": c})
				}
			case []any:
				for _, item := range c {
					bm, ok := item.(map[string]any)
					if !ok {
						continue
					}
					btype, _ := bm["type"].(string)
					if btype == "text" {
						if txt, _ := bm["text"].(string); txt == "" {
							continue
						}
					}
					cloned := cloneMap(bm)
					if btype == "tool_result" {
						if cc := hoistNestedToolResultCacheControl(cloned["content"]); cc != nil {
							cloned["cache_control"] = cc
						}
						cloned["content"] = stripEmptyTextBlocks(cloned["content"])
					}
					blocks = append(blocks, cloned)
				}
			}
			if len(blocks) > 0 {
				appendMsg("user", blocks)
			}
		}
	}
	flushPendingResults()

	if len(claudeMsgs) == 0 {
		claudeMsgs = []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "."}}},
		}
	}
	out["messages"] = claudeMsgs

	// If history references tool_use but no tools declared, synthesize stub tools and set tool_choice: none.
	if len(claudeTools) == 0 && len(referencedToolNames) > 0 {
		for name := range referencedToolNames {
			claudeTools = append(claudeTools, map[string]any{
				"name":         name,
				"description":  "Stub tool for history continuity",
				"input_schema": map[string]any{"type": "object", "properties": map[string]any{}},
			})
		}
		if _, hasTC := in["tool_choice"]; !hasTC {
			out["tool_choice"] = map[string]any{"type": "none"}
		}
	}
	if len(claudeTools) > 0 {
		out["tools"] = claudeTools
	}

	// tool_choice & parallel_tool_calls.
	forcedToolChoice := false
	if tc, ok := in["tool_choice"]; ok {
		mappedTC, forced := mapOpenAIToolChoiceToClaude(tc)
		forcedToolChoice = forced
		if mappedTC != nil {
			out["tool_choice"] = mappedTC
		}
	}
	if ptc, ok := in["parallel_tool_calls"].(bool); ok && !ptc {
		tcMap, _ := out["tool_choice"].(map[string]any)
		if tcMap == nil {
			tcMap = map[string]any{"type": "auto"}
		}
		if tcMap["type"] != "none" {
			tcMap["disable_parallel_tool_use"] = true
			out["tool_choice"] = tcMap
		}
	}

	// Thinking & effort mapping.
	var thinkingObj map[string]any
	if existingThinking, ok := in["thinking"].(map[string]any); ok {
		thinkingObj = cloneMap(existingThinking)
	} else if effort != "" {
		thinkingObj = effortToClaudeThinking(effort)
	}

	if forcedToolChoice {
		thinkingObj = nil
	}
	if thinkingObj != nil {
		budget, hasBudget := asInt(thinkingObj["budget_tokens"])
		if hasBudget && budget > 0 {
			if maxTokens <= budget {
				maxTokens = budget + 1024
			}
		}
		out["thinking"] = thinkingObj
	} else if temp, ok := in["temperature"]; ok {
		out["temperature"] = temp
	}

	out["max_tokens"] = maxTokens
	if topP, ok := in["top_p"]; ok && thinkingObj == nil {
		out["top_p"] = topP
	}
	if stop, ok := in["stop"]; ok {
		switch sv := stop.(type) {
		case string:
			if sv != "" {
				out["stop_sequences"] = []string{sv}
			}
		case []any:
			out["stop_sequences"] = sv
		}
	}

	if preserveCacheControl {
		enforceMax4CacheControl(out)
	} else {
		stripAllCacheControl(out)
	}

	return json.Marshal(out)
}

func unwrapOpenAIToolToClaude(tm map[string]any) map[string]any {
	var fn map[string]any
	tType, _ := tm["type"].(string)
	switch {
	case tType == "function" || tm["function"] != nil:
		fn, _ = tm["function"].(map[string]any)
	case tType == "custom" || tm["custom"] != nil:
		fn, _ = tm["custom"].(map[string]any)
	case tm["name"] != nil:
		fn = tm
	}
	if fn == nil {
		return nil
	}
	name, _ := fn["name"].(string)
	if name == "" {
		return nil
	}
	desc, _ := fn["description"].(string)
	schema, _ := fn["parameters"].(map[string]any)
	if schema == nil {
		schema, _ = fn["input_schema"].(map[string]any)
	}
	schema = normalizeInputSchema(schema)
	res := map[string]any{
		"name":         name,
		"description":  desc,
		"input_schema": schema,
	}
	if strict, ok := fn["strict"].(bool); ok && strict {
		res["strict"] = true
	}
	if dl, ok := tm["defer_loading"].(bool); ok && dl {
		res["defer_loading"] = true
	} else if dl, ok := fn["defer_loading"].(bool); ok && dl {
		res["defer_loading"] = true
	}
	if cc, ok := tm["cache_control"].(map[string]any); ok {
		res["cache_control"] = cloneMap(cc)
	}
	return res
}

func normalizeInputSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	out := cloneMap(schema)
	if t, _ := out["type"].(string); t == "" || t == "object" {
		if _, hasProps := out["properties"]; !hasProps {
			out["properties"] = map[string]any{}
		}
		if t == "" {
			out["type"] = "object"
		}
	}
	return out
}

func mapOpenAIToolChoiceToClaude(tc any) (map[string]any, bool) {
	switch v := tc.(type) {
	case string:
		switch v {
		case "auto":
			return map[string]any{"type": "auto"}, false
		case "none":
			return map[string]any{"type": "none"}, false
		case "required":
			return map[string]any{"type": "any"}, true
		}
	case map[string]any:
		t, _ := v["type"].(string)
		switch t {
		case "function":
			if fn, ok := v["function"].(map[string]any); ok {
				if name, _ := fn["name"].(string); name != "" {
					return map[string]any{"type": "tool", "name": name}, true
				}
			}
		case "auto", "none":
			return cloneMap(v), false
		case "any", "tool":
			return cloneMap(v), true
		}
	}
	return nil, false
}

func effortToClaudeThinking(effort string) map[string]any {
	switch strings.ToLower(effort) {
	case "low":
		return map[string]any{"type": "enabled", "budget_tokens": 1024}
	case "medium":
		return map[string]any{"type": "enabled", "budget_tokens": 10240}
	case "high":
		return map[string]any{"type": "enabled", "budget_tokens": 131072}
	case "xhigh":
		return map[string]any{"type": "adaptive"}
	default:
		return nil
	}
}

func hoistNestedToolResultCacheControl(content any) map[string]any {
	arr, ok := content.([]any)
	if !ok {
		return nil
	}
	var hoisted map[string]any
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if cc, ok := m["cache_control"].(map[string]any); ok {
			hoisted = cloneMap(cc)
			delete(m, "cache_control")
		}
	}
	return hoisted
}

func stripEmptyTextBlocks(content any) any {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var out []any
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if m["type"] == "text" {
				if txt, _ := m["text"].(string); txt == "" {
					continue
				}
			}
			out = append(out, m)
		}
		if len(out) == 0 {
			return ""
		}
		return out
	default:
		return ""
	}
}

func normalizeContentToString(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			if m, ok := item.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "text" || t == "input_text" || t == "output_text" {
					if txt, _ := m["text"].(string); txt != "" {
						parts = append(parts, txt)
					}
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

// enforceMax4CacheControl keeps the last 4 cache_control breakpoints across system -> tools -> messages.
func enforceMax4CacheControl(body map[string]any) {
	type ref struct {
		holder map[string]any
	}
	var markers []ref
	if sys, ok := body["system"].([]map[string]any); ok {
		for _, b := range sys {
			if _, has := b["cache_control"]; has {
				markers = append(markers, ref{b})
			}
		}
	}
	if tools, ok := body["tools"].([]map[string]any); ok {
		for _, t := range tools {
			if dl, _ := t["defer_loading"].(bool); dl {
				delete(t, "cache_control")
				continue
			}
			if _, has := t["cache_control"]; has {
				markers = append(markers, ref{t})
			}
		}
	}
	if msgs, ok := body["messages"].([]map[string]any); ok {
		for _, m := range msgs {
			if blocks, ok := m["content"].([]map[string]any); ok {
				for _, b := range blocks {
					if _, has := b["cache_control"]; has {
						markers = append(markers, ref{b})
					}
				}
			}
		}
	}
	if len(markers) <= 4 {
		return
	}
	excess := len(markers) - 4
	for i := 0; i < excess; i++ {
		delete(markers[i].holder, "cache_control")
	}
}

func stripAllCacheControl(body map[string]any) {
	if sys, ok := body["system"].([]map[string]any); ok {
		for _, b := range sys {
			delete(b, "cache_control")
		}
	}
	if tools, ok := body["tools"].([]map[string]any); ok {
		for _, t := range tools {
			delete(t, "cache_control")
		}
	}
	if msgs, ok := body["messages"].([]map[string]any); ok {
		for _, m := range msgs {
			if blocks, ok := m["content"].([]map[string]any); ok {
				for _, b := range blocks {
					delete(b, "cache_control")
				}
			}
		}
	}
}

// ClaudeToOpenAIRequest translates an Anthropic Messages request into OpenAI Chat Completions format.
func ClaudeToOpenAIRequest(body []byte, model string, stream bool, _ bool) ([]byte, error) {
	var in map[string]any
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, errors.New("invalid request JSON")
	}
	out := make(map[string]any)
	targetModel := model
	if targetModel == "" {
		targetModel, _ = in["model"].(string)
	}
	out["model"] = targetModel
	if stream {
		out["stream"] = true
	}
	if mt, ok := in["max_tokens"]; ok {
		out["max_tokens"] = mt
	}
	if temp, ok := in["temperature"]; ok {
		out["temperature"] = temp
	}
	if topP, ok := in["top_p"]; ok {
		out["top_p"] = topP
	}

	var openMsgs []map[string]any
	// Flatten system, stripping leading x-anthropic-billing-header:...
	if sysRaw, ok := in["system"]; ok {
		var sysParts []string
		switch s := sysRaw.(type) {
		case string:
			txt := stripBillingHeader(s)
			if strings.TrimSpace(txt) != "" {
				sysParts = append(sysParts, txt)
			}
		case []any:
			for _, item := range s {
				if m, ok := item.(map[string]any); ok {
					txt, _ := m["text"].(string)
					txt = stripBillingHeader(txt)
					if strings.TrimSpace(txt) != "" {
						sysParts = append(sysParts, txt)
					}
				}
			}
		}
		if len(sysParts) > 0 {
			openMsgs = append(openMsgs, map[string]any{
				"role":    "system",
				"content": strings.Join(sysParts, "\n"),
			})
		}
	}

	// Tools & hoisted tool_addition blocks.
	var openTools []map[string]any
	if rawTools, ok := in["tools"].([]any); ok {
		for _, rt := range rawTools {
			tm, ok := rt.(map[string]any)
			if !ok {
				continue
			}
			name, _ := tm["name"].(string)
			if name == "" {
				continue
			}
			desc, _ := tm["description"].(string)
			params := tm["input_schema"]
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			openTools = append(openTools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        name,
					"description": desc,
					"parameters":  params,
				},
			})
		}
	}

	rawMsgs, _ := in["messages"].([]any)
	for _, rm := range rawMsgs {
		msg, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" {
			// Mid-conversation system demoted to user.
			txt := normalizeContentToString(msg["content"])
			if txt != "" {
				openMsgs = append(openMsgs, map[string]any{"role": "user", "content": txt})
			}
			continue
		}

		switch c := msg["content"].(type) {
		case string:
			openMsgs = append(openMsgs, map[string]any{"role": role, "content": c})
		case []any:
			var textParts []string
			var reasoningParts []string
			var toolCalls []map[string]any
			var toolResults []map[string]any
			var trailingImages []map[string]any

			for _, item := range c {
				bm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				btype, _ := bm["type"].(string)
				switch btype {
				case "text":
					if txt, _ := bm["text"].(string); txt != "" {
						textParts = append(textParts, txt)
					}
				case "thinking":
					if th, _ := bm["thinking"].(string); th != "" {
						reasoningParts = append(reasoningParts, th)
					}
				case "tool_use":
					id, _ := bm["id"].(string)
					name, _ := bm["name"].(string)
					argsBytes, _ := json.Marshal(bm["input"])
					args := string(argsBytes)
					if args == "" || args == "null" {
						args = "{}"
					}
					toolCalls = append(toolCalls, map[string]any{
						"id":   id,
						"type": "function",
						"function": map[string]any{
							"name":      name,
							"arguments": args,
						},
					})
				case "tool_addition":
					if td, ok := bm["tool"].(map[string]any); ok {
						if def, ok := td["definition"].(map[string]any); ok {
							if hoisted := unwrapOpenAIToolToClaude(def); hoisted != nil {
								openTools = append(openTools, map[string]any{
									"type": "function",
									"function": map[string]any{
										"name":        hoisted["name"],
										"description": hoisted["description"],
										"parameters":  hoisted["input_schema"],
									},
								})
							}
						}
					} else if def, ok := bm["definition"].(map[string]any); ok {
						if hoisted := unwrapOpenAIToolToClaude(def); hoisted != nil {
							openTools = append(openTools, map[string]any{
								"type": "function",
								"function": map[string]any{
									"name":        hoisted["name"],
									"description": hoisted["description"],
									"parameters":  hoisted["input_schema"],
								},
							})
						}
					}
				case "tool_result":
					tid, _ := bm["tool_use_id"].(string)
					txt := extractToolResultTextAndImages(bm["content"], &trailingImages)
					if isErr, ok := bm["is_error"].(bool); ok && isErr {
						txt = "[tool_error: true]\n" + txt
					}
					toolResults = append(toolResults, map[string]any{
						"role":         "tool",
						"tool_call_id": tid,
						"content":      txt,
					})
				case "image":
					if imgPart := claudeImageToOpenAI(bm); imgPart != nil {
						trailingImages = append(trailingImages, imgPart)
					}
				}
			}

			if role == "assistant" {
				am := map[string]any{"role": "assistant"}
				if len(textParts) > 0 {
					am["content"] = strings.Join(textParts, "\n")
				} else if len(toolCalls) > 0 {
					am["content"] = nil
				} else {
					am["content"] = ""
				}
				if len(reasoningParts) > 0 {
					am["reasoning_content"] = strings.Join(reasoningParts, "\n")
				}
				if len(toolCalls) > 0 {
					am["tool_calls"] = toolCalls
				}
				openMsgs = append(openMsgs, am)
			} else {
				for _, tr := range toolResults {
					openMsgs = append(openMsgs, tr)
				}
				if len(textParts) > 0 {
					openMsgs = append(openMsgs, map[string]any{
						"role":    "user",
						"content": strings.Join(textParts, "\n"),
					})
				}
				if len(trailingImages) > 0 {
					openMsgs = append(openMsgs, map[string]any{
						"role":    "user",
						"content": trailingImages,
					})
				}
			}
		}
	}

	openMsgs = repairOpenAIToolMessages(openMsgs)
	out["messages"] = openMsgs
	if len(openTools) > 0 {
		out["tools"] = openTools
	}

	// tool_choice & disable_parallel_tool_use.
	if tc, ok := in["tool_choice"].(map[string]any); ok {
		t, _ := tc["type"].(string)
		switch t {
		case "auto":
			out["tool_choice"] = "auto"
		case "none":
			out["tool_choice"] = "none"
		case "any":
			out["tool_choice"] = "required"
		case "tool":
			if name, _ := tc["name"].(string); name != "" {
				out["tool_choice"] = map[string]any{
					"type":     "function",
					"function": map[string]any{"name": name},
				}
			}
		}
		if dptu, ok := tc["disable_parallel_tool_use"].(bool); ok && dptu {
			out["parallel_tool_calls"] = false
		}
	}

	// Effort mapping: output_config.effort > thinking.budget_tokens buckets.
	if oc, ok := in["output_config"].(map[string]any); ok {
		if eff, _ := oc["effort"].(string); eff != "" {
			out["reasoning_effort"] = eff
		}
	}
	if _, hasEff := out["reasoning_effort"]; !hasEff {
		if th, ok := in["thinking"].(map[string]any); ok {
			if t, _ := th["type"].(string); t == "adaptive" {
				out["reasoning_effort"] = "xhigh"
			} else if budget, ok := asInt(th["budget_tokens"]); ok && budget > 0 {
				switch {
				case budget <= 2048:
					out["reasoning_effort"] = "low"
				case budget <= 16384:
					out["reasoning_effort"] = "medium"
				default:
					out["reasoning_effort"] = "high"
				}
			}
		}
	}

	return json.Marshal(out)
}

func stripBillingHeader(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "x-anthropic-billing-header:") {
		if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
			return strings.TrimSpace(trimmed[idx+1:])
		}
		return ""
	}
	return s
}

func extractToolResultTextAndImages(content any, images *[]map[string]any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch m["type"] {
			case "text":
				if txt, _ := m["text"].(string); txt != "" {
					parts = append(parts, txt)
				}
			case "image":
				if img := claudeImageToOpenAI(m); img != nil {
					*images = append(*images, img)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func claudeImageToOpenAI(bm map[string]any) map[string]any {
	src, ok := bm["source"].(map[string]any)
	if !ok {
		return nil
	}
	mt, _ := src["media_type"].(string)
	data, _ := src["data"].(string)
	if data == "" {
		return nil
	}
	if mt == "" {
		mt = "image/png"
	}
	return map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": fmt.Sprintf("data:%s;base64,%s", mt, data)},
	}
}

// repairOpenAIToolMessages regroups tool responses after their issuing assistant, drops orphans,
// and inserts "[No response received]" for missing tool responses.
func repairOpenAIToolMessages(msgs []map[string]any) []map[string]any {
	toolResponses := map[string]map[string]any{}
	for _, m := range msgs {
		if m["role"] == "tool" {
			if tid, _ := m["tool_call_id"].(string); tid != "" {
				toolResponses[tid] = m
			}
		}
	}
	var out []map[string]any
	for _, m := range msgs {
		if m["role"] == "tool" {
			continue
		}
		out = append(out, m)
		if m["role"] == "assistant" {
			if tcs, ok := m["tool_calls"].([]map[string]any); ok && len(tcs) > 0 {
				for _, tc := range tcs {
					tid, _ := tc["id"].(string)
					if resp, found := toolResponses[tid]; found {
						out = append(out, resp)
						delete(toolResponses, tid)
					} else {
						out = append(out, map[string]any{
							"role":         "tool",
							"tool_call_id": tid,
							"content":      "[No response received]",
						})
					}
				}
			}
		}
	}
	return out
}

// ClaudeToOpenAIResponse translates a non-streaming Anthropic Message response to OpenAI Chat Completions.
func ClaudeToOpenAIResponse(raw []byte) ([]byte, error) {
	var in struct {
		ID         string `json:"id"`
		Model      string `json:"model"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type     string         `json:"type"`
			Text     string         `json:"text"`
			Thinking string         `json:"thinking"`
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Input    map[string]any `json:"input"`
		} `json:"content"`
		Usage struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, errors.New("invalid Claude response")
	}

	var textBuf, thinkBuf strings.Builder
	var toolCalls []map[string]any
	for _, b := range in.Content {
		switch b.Type {
		case "text":
			textBuf.WriteString(b.Text)
		case "thinking":
			thinkBuf.WriteString(b.Thinking)
		case "tool_use":
			argsBytes, _ := json.Marshal(b.Input)
			args := string(argsBytes)
			if args == "" || args == "null" {
				args = "{}"
			}
			toolCalls = append(toolCalls, map[string]any{
				"id":   b.ID,
				"type": "function",
				"function": map[string]any{
					"name":      b.Name,
					"arguments": args,
				},
			})
		}
	}

	msg := map[string]any{
		"role":    "assistant",
		"content": textBuf.String(),
	}
	if len(toolCalls) > 0 && textBuf.Len() == 0 {
		msg["content"] = nil
	}
	if thinkBuf.Len() > 0 {
		msg["reasoning_content"] = thinkBuf.String()
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}

	// Exclude cache_creation_input_tokens from prompt_tokens per parity spec #2215.
	promptTokens := in.Usage.InputTokens + in.Usage.CacheReadInputTokens
	completionTokens := in.Usage.OutputTokens

	return json.Marshal(map[string]any{
		"id":      in.ID,
		"object":  "chat.completion",
		"created": 0,
		"model":   in.Model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"message":       msg,
				"finish_reason": ClaudeStopReasonToOpenAI(in.StopReason),
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		},
	})
}

// OpenAIToClaudeResponse translates a non-streaming OpenAI Chat Completions response to Anthropic Message format.
func OpenAIToClaudeResponse(raw []byte, requestedThinking *bool) ([]byte, error) {
	var in struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          *string `json:"content"`
				ReasoningContent string  `json:"reasoning_content"`
				Refusal          string  `json:"refusal"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			PromptTokensDetails struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Choices) == 0 {
		return nil, errors.New("invalid OpenAI response")
	}

	ch := in.Choices[0]
	var blocks []map[string]any
	hasContent := ch.Message.Content != nil && *ch.Message.Content != ""
	hasToolCalls := len(ch.Message.ToolCalls) > 0

	if ch.Message.ReasoningContent != "" {
		if requestedThinking != nil && !*requestedThinking && !hasContent && !hasToolCalls {
			blocks = append(blocks, map[string]any{"type": "text", "text": ch.Message.ReasoningContent})
		} else {
			blocks = append(blocks, map[string]any{
				"type":      "thinking",
				"thinking":  ch.Message.ReasoningContent,
				"signature": "",
			})
		}
	}
	if hasContent {
		blocks = append(blocks, map[string]any{"type": "text", "text": *ch.Message.Content})
	}
	for _, tc := range ch.Message.ToolCalls {
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    SanitizeToolID(tc.ID),
			"name":  tc.Function.Name,
			"input": ParseJSONObject(tc.Function.Arguments),
		})
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": ""})
	}

	stopReason := OpenAIFinishReasonToClaude(ch.FinishReason)
	if hasToolCalls && stopReason == "end_turn" {
		stopReason = "tool_use"
	}

	cached := in.Usage.PromptTokensDetails.CachedTokens
	inputTokens := in.Usage.PromptTokens - cached
	if inputTokens < 0 {
		inputTokens = 0
	}

	usage := map[string]any{
		"input_tokens":  inputTokens,
		"output_tokens": in.Usage.CompletionTokens,
	}
	if cached > 0 {
		usage["cache_read_input_tokens"] = cached
	}

	return json.Marshal(map[string]any{
		"id":            in.ID,
		"type":          "message",
		"role":          "assistant",
		"model":         in.Model,
		"content":       blocks,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         usage,
	})
}

// claudeToOpenAIStream translates Anthropic SSE events to OpenAI Chat Completion chunks.
type claudeToOpenAIStream struct {
	model             string
	id                string
	startInputTokens  int64
	startCachedTokens int64
	blockTypes        map[int]string
	toolCallIdx       map[int]int
	toolArgsSeen      map[int]bool
	nextToolIdx       int
	pendingThinkClose bool
	finishReasonSent  bool
	roleSent          bool
}

// NewClaudeToOpenAIStream creates a stateful Anthropic -> OpenAI SSE translator.
func NewClaudeToOpenAIStream(model string) StreamTranslator {
	return &claudeToOpenAIStream{
		model:        model,
		blockTypes:   make(map[int]string),
		toolCallIdx:  make(map[int]int),
		toolArgsSeen: make(map[int]bool),
	}
}

func (s *claudeToOpenAIStream) chunk(delta map[string]any, finishReason *string, usage map[string]any) []byte {
	choice := map[string]any{"index": 0, "delta": delta}
	if finishReason != nil {
		choice["finish_reason"] = *finishReason
	}
	payload := map[string]any{
		"id":      s.id,
		"object":  "chat.completion.chunk",
		"created": 0,
		"model":   s.model,
		"choices": []any{choice},
	}
	if usage != nil {
		payload["usage"] = usage
	}
	return formatSSE("", payload)
}

func (s *claudeToOpenAIStream) ProcessLine(line []byte) ([][]byte, error) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nil, nil
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if len(data) == 0 {
		return nil, nil
	}
	var ev struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage struct {
				InputTokens          int64 `json:"input_tokens"`
				CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
		ContentBlock struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
		Usage struct {
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return nil, nil
	}

	var out [][]byte
	switch ev.Type {
	case "message_start":
		if ev.Message.ID != "" {
			s.id = ev.Message.ID
		}
		if ev.Message.Model != "" {
			s.model = ev.Message.Model
		}
		s.startInputTokens = ev.Message.Usage.InputTokens
		s.startCachedTokens = ev.Message.Usage.CacheReadInputTokens
		if !s.roleSent {
			s.roleSent = true
			out = append(out, s.chunk(map[string]any{"role": "assistant"}, nil, nil))
		}

	case "content_block_start":
		s.blockTypes[ev.Index] = ev.ContentBlock.Type
		switch ev.ContentBlock.Type {
		case "thinking":
			out = append(out, s.chunk(map[string]any{"reasoning_content": ""}, nil, nil))
		case "redacted_thinking":
			// Silent per spec.
		case "tool_use":
			idx := s.nextToolIdx
			s.nextToolIdx++
			s.toolCallIdx[ev.Index] = idx
			out = append(out, s.chunk(map[string]any{
				"tool_calls": []any{
					map[string]any{
						"index": idx,
						"id":    ev.ContentBlock.ID,
						"type":  "function",
						"function": map[string]any{
							"name":      ev.ContentBlock.Name,
							"arguments": "",
						},
					},
				},
			}, nil, nil))
		}

	case "content_block_delta":
		switch ev.Delta.Type {
		case "text_delta":
			if s.pendingThinkClose {
				s.pendingThinkClose = false
			}
			out = append(out, s.chunk(map[string]any{"content": ev.Delta.Text}, nil, nil))
		case "thinking_delta":
			out = append(out, s.chunk(map[string]any{"reasoning_content": ev.Delta.Thinking}, nil, nil))
		case "signature_delta":
			// Silent per spec.
		case "input_json_delta":
			idx := s.toolCallIdx[ev.Index]
			s.toolArgsSeen[ev.Index] = true
			out = append(out, s.chunk(map[string]any{
				"tool_calls": []any{
					map[string]any{
						"index":    idx,
						"function": map[string]any{"arguments": ev.Delta.PartialJSON},
					},
				},
			}, nil, nil))
		}

	case "content_block_stop":
		switch s.blockTypes[ev.Index] {
		case "thinking":
			s.pendingThinkClose = true
		case "tool_use":
			if !s.toolArgsSeen[ev.Index] {
				idx := s.toolCallIdx[ev.Index]
				out = append(out, s.chunk(map[string]any{
					"tool_calls": []any{
						map[string]any{
							"index":    idx,
							"function": map[string]any{"arguments": "{}"},
						},
					},
				}, nil, nil))
			}
		}

	case "message_delta":
		if s.pendingThinkClose && s.nextToolIdx == 0 {
			s.pendingThinkClose = false
		}
		fr := ClaudeStopReasonToOpenAI(ev.Delta.StopReason)
		promptTok := s.startInputTokens + s.startCachedTokens
		compTok := ev.Usage.OutputTokens
		usage := map[string]any{
			"prompt_tokens":     promptTok,
			"completion_tokens": compTok,
			"total_tokens":      promptTok + compTok,
		}
		s.finishReasonSent = true
		out = append(out, s.chunk(map[string]any{}, &fr, usage))

	case "message_stop":
		if !s.finishReasonSent {
			fr := "stop"
			if s.nextToolIdx > 0 {
				fr = "tool_calls"
			}
			s.finishReasonSent = true
			out = append(out, s.chunk(map[string]any{}, &fr, nil))
		}
		out = append(out, formatSSE("", "[DONE]"))
	}
	return out, nil
}

func (s *claudeToOpenAIStream) Flush() ([][]byte, error) {
	if s.finishReasonSent {
		return nil, nil
	}
	fr := "stop"
	if s.nextToolIdx > 0 {
		fr = "tool_calls"
	}
	s.finishReasonSent = true
	return [][]byte{
		s.chunk(map[string]any{}, &fr, nil),
		formatSSE("", "[DONE]"),
	}, nil
}

// openAIToClaudeStream translates OpenAI Chat Completion SSE chunks to Anthropic SSE events.
type openAIToClaudeStream struct {
	model                string
	requestedThinking    *bool
	msgID                string
	started              bool
	nextBlockIdx         int
	activeBlockType      string
	activeBlockIdx       int
	activeToolIdx        int
	toolStates           map[int]*openAIToolStreamState
	hasUsage             bool
	promptTokens         int64
	completionTokens     int64
	cachedTokens         int64
	pendingFinishReason  string
	claudeFinishEmitted  bool
	hasAnyToolCall       bool
}

type openAIToolStreamState struct {
	id         string
	name       string
	started    bool
	blockIdx   int
	argsBuffer strings.Builder
}

// NewOpenAIToClaudeStream creates a stateful OpenAI -> Anthropic SSE translator.
func NewOpenAIToClaudeStream(model string, requestedThinking *bool) StreamTranslator {
	return &openAIToClaudeStream{
		model:             model,
		requestedThinking: requestedThinking,
		toolStates:        make(map[int]*openAIToolStreamState),
		activeToolIdx:     -1,
	}
}

func (s *openAIToClaudeStream) closeActiveBlock() [][]byte {
	if s.activeBlockType == "" {
		return nil
	}
	ev := formatSSE("content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": s.activeBlockIdx,
	})
	s.activeBlockType = ""
	s.activeToolIdx = -1
	return [][]byte{ev}
}

func (s *openAIToClaudeStream) emitFinish() [][]byte {
	if s.claudeFinishEmitted {
		return nil
	}
	s.claudeFinishEmitted = true
	var out [][]byte

	// Flush any pending tool_calls that never received full identity.
	for _, st := range s.toolStates {
		if !st.started && (st.id != "" || st.name != "") {
			out = append(out, s.closeActiveBlock()...)
			idx := s.nextBlockIdx
			s.nextBlockIdx++
			st.started = true
			st.blockIdx = idx
			s.activeBlockType = "tool_use"
			s.activeBlockIdx = idx
			out = append(out, formatSSE("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    SanitizeToolID(st.id),
					"name":  st.name,
					"input": map[string]any{},
				},
			}))
			if st.argsBuffer.Len() > 0 {
				out = append(out, formatSSE("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": idx,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": st.argsBuffer.String()},
				}))
			}
		}
	}
	out = append(out, s.closeActiveBlock()...)

	stopReason := OpenAIFinishReasonToClaude(s.pendingFinishReason)
	if s.hasAnyToolCall && stopReason == "end_turn" {
		stopReason = "tool_use"
	}
	inputTok := s.promptTokens - s.cachedTokens
	if inputTok < 0 {
		inputTok = 0
	}
	usage := map[string]any{
		"input_tokens":  inputTok,
		"output_tokens": s.completionTokens,
	}
	if s.cachedTokens > 0 {
		usage["cache_read_input_tokens"] = s.cachedTokens
	}
	out = append(out, formatSSE("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil},
		"usage": usage,
	}))
	out = append(out, formatSSE("message_stop", map[string]any{"type": "message_stop"}))
	return out
}

func (s *openAIToClaudeStream) ProcessLine(line []byte) ([][]byte, error) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nil, nil
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if bytes.Equal(data, []byte("[DONE]")) {
		if s.pendingFinishReason != "" && !s.claudeFinishEmitted {
			return s.emitFinish(), nil
		}
		return nil, nil
	}

	var chunk struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Delta        struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			PromptTokensDetails struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil {
		return nil, nil
	}

	var out [][]byte
	// Track usage BEFORE choices guard to capture trailing usage-only chunks.
	if chunk.Usage != nil {
		s.hasUsage = true
		s.promptTokens = chunk.Usage.PromptTokens
		s.completionTokens = chunk.Usage.CompletionTokens
		s.cachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
		if s.pendingFinishReason != "" && !s.claudeFinishEmitted {
			out = append(out, s.emitFinish()...)
			return out, nil
		}
	}
	if len(chunk.Choices) == 0 {
		return out, nil
	}

	if chunk.ID != "" {
		s.msgID = chunk.ID
	}
	if chunk.Model != "" {
		s.model = chunk.Model
	}
	if !s.started {
		s.started = true
		out = append(out, formatSSE("message_start", map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id":      s.msgID,
				"type":    "message",
				"role":    "assistant",
				"model":   s.model,
				"content": []any{},
				"usage":   map[string]any{"input_tokens": 0, "output_tokens": 0},
			},
		}))
	}

	ch := chunk.Choices[0]
	if ch.Delta.ReasoningContent != "" {
		if s.requestedThinking == nil || *s.requestedThinking {
			if s.activeBlockType != "thinking" {
				out = append(out, s.closeActiveBlock()...)
				idx := s.nextBlockIdx
				s.nextBlockIdx++
				s.activeBlockType = "thinking"
				s.activeBlockIdx = idx
				out = append(out, formatSSE("content_block_start", map[string]any{
					"type":          "content_block_start",
					"index":         idx,
					"content_block": map[string]any{"type": "thinking", "thinking": ""},
				}))
			}
			out = append(out, formatSSE("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": s.activeBlockIdx,
				"delta": map[string]any{"type": "thinking_delta", "thinking": ch.Delta.ReasoningContent},
			}))
		}
	}

	if ch.Delta.Content != "" {
		if s.activeBlockType != "text" {
			out = append(out, s.closeActiveBlock()...)
			idx := s.nextBlockIdx
			s.nextBlockIdx++
			s.activeBlockType = "text"
			s.activeBlockIdx = idx
			out = append(out, formatSSE("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         idx,
				"content_block": map[string]any{"type": "text", "text": ""},
			}))
		}
		out = append(out, formatSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": s.activeBlockIdx,
			"delta": map[string]any{"type": "text_delta", "text": ch.Delta.Content},
		}))
	}

	for _, tc := range ch.Delta.ToolCalls {
		s.hasAnyToolCall = true
		st, ok := s.toolStates[tc.Index]
		if !ok {
			st = &openAIToolStreamState{}
			s.toolStates[tc.Index] = st
		}
		if tc.ID != "" {
			st.id = tc.ID
		}
		if tc.Function.Name != "" {
			st.name = tc.Function.Name
		}
		if tc.Function.Arguments != "" {
			st.argsBuffer.WriteString(tc.Function.Arguments)
		}

		// Deferred content_block_start: wait until id or name arrives.
		if !st.started {
			if st.id == "" && st.name == "" {
				continue
			}
			out = append(out, s.closeActiveBlock()...)
			idx := s.nextBlockIdx
			s.nextBlockIdx++
			st.started = true
			st.blockIdx = idx
			s.activeBlockType = "tool_use"
			s.activeBlockIdx = idx
			s.activeToolIdx = tc.Index
			out = append(out, formatSSE("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    SanitizeToolID(st.id),
					"name":  st.name,
					"input": map[string]any{},
				},
			}))
			if st.argsBuffer.Len() > 0 {
				out = append(out, formatSSE("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": idx,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": st.argsBuffer.String()},
				}))
				st.argsBuffer.Reset()
			}
		} else if tc.Function.Arguments != "" {
			out = append(out, formatSSE("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": st.blockIdx,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": tc.Function.Arguments},
			}))
			st.argsBuffer.Reset()
		}
	}

	if ch.FinishReason != "" && !s.claudeFinishEmitted {
		s.pendingFinishReason = ch.FinishReason
		if s.hasUsage {
			out = append(out, s.emitFinish()...)
		}
	}
	return out, nil
}

func (s *openAIToClaudeStream) Flush() ([][]byte, error) {
	if s.claudeFinishEmitted {
		return nil, nil
	}
	if s.started && s.pendingFinishReason == "" {
		// Early EOF without finish_reason -> emit Anthropic error event.
		return [][]byte{
			formatSSE("error", map[string]any{
				"type":  "error",
				"error": map[string]any{"type": "api_error", "message": "Upstream stream terminated unexpectedly"},
			}),
		}, nil
	}
	if s.started {
		return s.emitFinish(), nil
	}
	return nil, nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}
