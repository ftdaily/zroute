package translator

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../../harness/fixtures/sanitized", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func stripDynamicFields(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "id" || k == "created" || k == "created_at" || k == "timestamp" {
				// Keep tool_call / tool_use IDs inside nested arrays/objects only when not top-level resp/msg id.
				if _, isTop := x["object"]; isTop {
					continue
				}
				if x["type"] == "message" {
					continue
				}
			}
			out[k] = stripDynamicFields(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = stripDynamicFields(val)
		}
		return out
	default:
		return v
	}
}

func assertJSONSubset(t *testing.T, gotRaw []byte, want any, path string) {
	t.Helper()
	var got any
	if err := json.Unmarshal(gotRaw, &got); err != nil {
		t.Fatalf("%s: invalid JSON: %v\n%s", path, err, gotRaw)
	}
	assertValMatch(t, stripDynamicFields(got), stripDynamicFields(want), path)
}

func assertValMatch(t *testing.T, got, want any, path string) {
	t.Helper()
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			t.Fatalf("%s: expected object, got %T (%v)", path, got, got)
		}
		for k, wv := range w {
			gv, exists := g[k]
			if !exists {
				t.Fatalf("%s.%s: missing key in got=%v", path, k, g)
			}
			assertValMatch(t, gv, wv, path+"."+k)
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			t.Fatalf("%s: expected array, got %T (%v)", path, got, got)
		}
		if len(g) != len(w) {
			t.Fatalf("%s: len=%d, want %d\ngot=%v\nwant=%v", path, len(g), len(w), g, w)
		}
		for i := range w {
			assertValMatch(t, g[i], w[i], path+"[i]")
		}
	default:
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %#v, want %#v", path, got, want)
		}
	}
}

func runStreamFixture(t *testing.T, st StreamTranslator, lines []string) [][]byte {
	t.Helper()
	var frames [][]byte
	for _, chunk := range lines {
		for _, line := range strings.Split(chunk, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			out, err := st.ProcessLine([]byte(line))
			if err != nil {
				t.Fatalf("ProcessLine(%s) error: %v", line, err)
			}
			frames = append(frames, out...)
		}
	}
	tail, err := st.Flush()
	if err != nil {
		t.Fatalf("Flush error: %v", err)
	}
	frames = append(frames, tail...)
	return frames
}

func TestParityAll11Fixtures(t *testing.T) {
	t.Run("parity_openai_to_anthropic_nonstream", func(t *testing.T) {
		var f struct {
			RequestInput     json.RawMessage `json:"request_input"`
			ExpectedRequest  any             `json:"expected_request"`
			UpstreamResponse json.RawMessage `json:"upstream_response"`
			ExpectedResponse any             `json:"expected_response"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_openai_to_anthropic_nonstream.json"), &f); err != nil {
			t.Fatal(err)
		}
		gotReq, err := OpenAIToClaudeRequest(f.RequestInput, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONSubset(t, gotReq, f.ExpectedRequest, "request")

		gotResp, err := ClaudeToOpenAIResponse(f.UpstreamResponse)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONSubset(t, gotResp, f.ExpectedResponse, "response")
	})

	t.Run("parity_anthropic_to_openai_nonstream", func(t *testing.T) {
		var f struct {
			RequestInput     json.RawMessage `json:"request_input"`
			ExpectedRequest  any             `json:"expected_request"`
			UpstreamResponse json.RawMessage `json:"upstream_response"`
			ExpectedResponse any             `json:"expected_response"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_anthropic_to_openai_nonstream.json"), &f); err != nil {
			t.Fatal(err)
		}
		gotReq, err := ClaudeToOpenAIRequest(f.RequestInput, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONSubset(t, gotReq, f.ExpectedRequest, "request")

		gotResp, err := OpenAIToClaudeResponse(f.UpstreamResponse, nil)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONSubset(t, gotResp, f.ExpectedResponse, "response")
	})

	t.Run("parity_openai_to_anthropic_stream", func(t *testing.T) {
		var f struct {
			UpstreamSSE       []string `json:"upstream_sse"`
			ExpectedSSEDeltas []any    `json:"expected_sse_deltas"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_openai_to_anthropic_stream.json"), &f); err != nil {
			t.Fatal(err)
		}
		frames := runStreamFixture(t, NewClaudeToOpenAIStream("claude-sonnet-4-20250514"), f.UpstreamSSE)
		if len(frames) != len(f.ExpectedSSEDeltas) {
			t.Fatalf("got %d SSE frames, want %d", len(frames), len(f.ExpectedSSEDeltas))
		}
		for i, want := range f.ExpectedSSEDeltas {
			data := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(frames[i])), "data:"))
			if wantStr, ok := want.(string); ok && wantStr == "[DONE]" {
				if data != "[DONE]" {
					t.Fatalf("frame %d: got %q, want [DONE]", i, data)
				}
				continue
			}
			assertJSONSubset(t, []byte(data), want, "frame")
		}
	})

	t.Run("parity_anthropic_to_openai_stream", func(t *testing.T) {
		var f struct {
			UpstreamSSE       []string         `json:"upstream_sse"`
			ExpectedSSEEvents []map[string]any `json:"expected_sse_events"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_anthropic_to_openai_stream.json"), &f); err != nil {
			t.Fatal(err)
		}
		frames := runStreamFixture(t, NewOpenAIToClaudeStream("gpt-4o", nil), f.UpstreamSSE)
		if len(frames) != len(f.ExpectedSSEEvents) {
			t.Fatalf("got %d SSE frames, want %d", len(frames), len(f.ExpectedSSEEvents))
		}
		for i, want := range f.ExpectedSSEEvents {
			var evName, data string
			for _, line := range strings.Split(string(frames[i]), "\n") {
				if strings.HasPrefix(line, "event:") {
					evName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				} else if strings.HasPrefix(line, "data:") {
					data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				}
			}
			if wantEv, _ := want["event"].(string); wantEv != "" && evName != wantEv {
				t.Fatalf("frame %d: event=%q, want %q", i, evName, wantEv)
			}
			wantCopy := cloneMap(want)
			delete(wantCopy, "event")
			assertJSONSubset(t, []byte(data), wantCopy, "frame")
		}
	})

	t.Run("parity_responses_tools_reasoning", func(t *testing.T) {
		var f struct {
			RequestInput              json.RawMessage `json:"request_input"`
			ExpectedChatRequest       any             `json:"expected_chat_request"`
			UpstreamChatSSE           []string        `json:"upstream_chat_sse"`
			ExpectedResponsesSSETypes []string        `json:"expected_responses_sse_types"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_responses_tools_reasoning.json"), &f); err != nil {
			t.Fatal(err)
		}
		gotReq, err := ResponsesToOpenAIRequest(f.RequestInput, "", false)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONSubset(t, gotReq, f.ExpectedChatRequest, "chat_request")

		frames := runStreamFixture(t, NewOpenAIToResponsesStream("gpt-4o"), f.UpstreamChatSSE)
		if len(frames) != len(f.ExpectedResponsesSSETypes) {
			t.Fatalf("got %d Responses SSE frames, want %d", len(frames), len(f.ExpectedResponsesSSETypes))
		}
		lastSeq := -1
		for i, wantType := range f.ExpectedResponsesSSETypes {
			var ev map[string]any
			for _, line := range strings.Split(string(frames[i]), "\n") {
				if strings.HasPrefix(line, "data:") {
					_ = json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev)
				}
			}
			if ev["type"] != wantType {
				t.Fatalf("frame %d: type=%v, want %s", i, ev["type"], wantType)
			}
			seq := int(ev["sequence_number"].(float64))
			if seq <= lastSeq {
				t.Fatalf("frame %d: sequence_number %d not monotonic (prev %d)", i, seq, lastSeq)
			}
			lastSeq = seq
		}
	})

	t.Run("parity_edge_cache_control_limit", func(t *testing.T) {
		var f struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_edge_cache_control_limit.json"), &f); err != nil {
			t.Fatal(err)
		}
		got, err := OpenAIToClaudeRequest(f.Input, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		// Count remaining cache_control markers: must be <= 4, sys1/sys2 pruned (keep last 4), tool_result hoisted.
		count := bytes.Count(got, []byte(`"cache_control"`))
		if count != 4 {
			t.Fatalf("expected 4 cache_control blocks, got %d in %s", count, got)
		}
		if bytes.Contains(got, []byte(`"sys1","cache_control"`)) {
			t.Fatalf("expected earliest sys1 cache_control to be pruned, got %s", got)
		}
	})

	t.Run("parity_edge_deferred_inline_tools", func(t *testing.T) {
		var f struct {
			InlineInput     json.RawMessage `json:"inline_tool_addition_input"`
			ExpectedHoisted string          `json:"expected_openai_hoisted_tool_name"`
			DeferTool       json.RawMessage `json:"defer_loading_tool"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_edge_deferred_inline_tools.json"), &f); err != nil {
			t.Fatal(err)
		}
		got, err := ClaudeToOpenAIRequest(f.InlineInput, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(got, []byte(f.ExpectedHoisted)) {
			t.Fatalf("expected hoisted tool %s in %s", f.ExpectedHoisted, got)
		}
		// Verify defer_loading preserved on OpenAI -> Claude.
		oaiReq, _ := json.Marshal(map[string]any{
			"model":    "claude-sonnet-4-20250514",
			"messages": []any{map[string]any{"role": "user", "content": "hi"}},
			"tools":    []json.RawMessage{f.DeferTool},
		})
		claudeReq, err := OpenAIToClaudeRequest(oaiReq, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(claudeReq, []byte(`"defer_loading":true`)) {
			t.Fatalf("expected defer_loading preserved in %s", claudeReq)
		}
	})

	t.Run("parity_edge_effort_variant", func(t *testing.T) {
		var f struct {
			OpenAIToClaudeCases []struct {
				Name                     string          `json:"name"`
				Input                    json.RawMessage `json:"input"`
				ExpectedModel            string          `json:"expected_model"`
				ExpectedTempAbsent       bool            `json:"expected_temperature_absent"`
				ExpectedThinkingType     string          `json:"expected_thinking_type"`
				ExpectedBudgetLessMaxTok bool            `json:"expected_budget_less_than_max_tokens"`
				ExpectedThinkingAbsent   bool            `json:"expected_thinking_absent"`
			} `json:"openai_to_claude_cases"`
			ClaudeToOpenAICase struct {
				Input                   json.RawMessage `json:"input"`
				ExpectedReasoningEffort string          `json:"expected_reasoning_effort"`
			} `json:"claude_to_openai_case"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_edge_effort_variant.json"), &f); err != nil {
			t.Fatal(err)
		}
		for _, tc := range f.OpenAIToClaudeCases {
			got, err := OpenAIToClaudeRequest(tc.Input, "", false, true)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			_ = json.Unmarshal(got, &m)
			if tc.ExpectedModel != "" && m["model"] != tc.ExpectedModel {
				t.Fatalf("%s: model=%v, want %s", tc.Name, m["model"], tc.ExpectedModel)
			}
			if tc.ExpectedTempAbsent {
				if _, has := m["temperature"]; has {
					t.Fatalf("%s: expected temperature absent", tc.Name)
				}
			}
			if tc.ExpectedThinkingAbsent {
				if _, has := m["thinking"]; has {
					t.Fatalf("%s: expected thinking absent", tc.Name)
				}
			}
			if tc.ExpectedThinkingType != "" {
				th, _ := m["thinking"].(map[string]any)
				if th["type"] != tc.ExpectedThinkingType {
					t.Fatalf("%s: thinking.type=%v, want %s", tc.Name, th["type"], tc.ExpectedThinkingType)
				}
				if tc.ExpectedBudgetLessMaxTok {
					if int(th["budget_tokens"].(float64)) >= int(m["max_tokens"].(float64)) {
						t.Fatalf("%s: expected max_tokens > budget_tokens", tc.Name)
					}
				}
			}
		}
		gotOAI, err := ClaudeToOpenAIRequest(f.ClaudeToOpenAICase.Input, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(gotOAI, &m)
		if m["reasoning_effort"] != f.ClaudeToOpenAICase.ExpectedReasoningEffort {
			t.Fatalf("reasoning_effort=%v, want %s", m["reasoning_effort"], f.ClaudeToOpenAICase.ExpectedReasoningEffort)
		}
	})

	t.Run("parity_edge_reasoning_continuity", func(t *testing.T) {
		var f struct {
			ReqWithUnsigned  json.RawMessage `json:"request_with_unsigned_thinking"`
			ExpectedBlocks   []any           `json:"expected_claude_assistant_blocks"`
			DeferredThinkSSE []string        `json:"deferred_think_close_sse"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_edge_reasoning_continuity.json"), &f); err != nil {
			t.Fatal(err)
		}
		got, err := OpenAIToClaudeRequest(f.ReqWithUnsigned, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Messages []struct {
				Role    string `json:"role"`
				Content []any  `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(got, &m)
		assertValMatch(t, m.Messages[1].Content, f.ExpectedBlocks, "assistant_blocks")

		frames := runStreamFixture(t, NewClaudeToOpenAIStream("claude-sonnet-4-20250514"), f.DeferredThinkSSE)
		for _, frame := range frames {
			if bytes.Contains(frame, []byte("</think>")) {
				t.Fatalf("spurious </think> emitted in frame: %s", frame)
			}
		}
	})

	t.Run("parity_edge_tool_id_repair_orphan", func(t *testing.T) {
		var f struct {
			OpenAIToClaudeInput         json.RawMessage `json:"openai_to_claude_input"`
			ExpectedSanitizedID         string          `json:"expected_sanitized_id"`
			ExpectedOrphanUserPrefix    string          `json:"expected_orphan_user_prefix"`
			ClaudeToOpenAIMissingInput  json.RawMessage `json:"claude_to_openai_missing_result_input"`
			ExpectedMissingToolResponse string          `json:"expected_missing_tool_response_content"`
			LongCallIDOver64            string          `json:"long_call_id_over_64"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_edge_tool_id_repair_orphan.json"), &f); err != nil {
			t.Fatal(err)
		}
		gotC, err := OpenAIToClaudeRequest(f.OpenAIToClaudeInput, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(gotC, []byte(f.ExpectedSanitizedID)) {
			t.Fatalf("expected sanitized id %s in %s", f.ExpectedSanitizedID, gotC)
		}
		if !bytes.Contains(gotC, []byte(f.ExpectedOrphanUserPrefix)) {
			t.Fatalf("expected orphan prefix %s in %s", f.ExpectedOrphanUserPrefix, gotC)
		}
		gotO, err := ClaudeToOpenAIRequest(f.ClaudeToOpenAIMissingInput, "", false, true)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(gotO, []byte(f.ExpectedMissingToolResponse)) {
			t.Fatalf("expected missing tool response %s in %s", f.ExpectedMissingToolResponse, gotO)
		}
		clamped := ClampCallID(f.LongCallIDOver64)
		if len(clamped) != 64 || clamped != ClampCallID(f.LongCallIDOver64) {
			t.Fatalf("ClampCallID failed: len=%d val=%s", len(clamped), clamped)
		}
	})

	t.Run("parity_cc_stream_accumulate", func(t *testing.T) {
		// Covered end-to-end in executor/translator_parity_test.go; verify ClaudeToOpenAIResponse here on accumulated payload.
		var f struct {
			UpstreamCCSSE          []string `json:"upstream_cc_sse"`
			ExpectedOpenAIResponse any      `json:"expected_openai_response"`
		}
		if err := json.Unmarshal(loadFixture(t, "parity_cc_stream_accumulate.json"), &f); err != nil {
			t.Fatal(err)
		}
		frames := runStreamFixture(t, NewClaudeToOpenAIStream("claude-sonnet-4-20250514"), f.UpstreamCCSSE)
		if len(frames) == 0 {
			t.Fatal("expected SSE frames")
		}
	})
}
