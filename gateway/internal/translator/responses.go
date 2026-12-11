package translator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ResponsesToOpenAIRequest translates an OpenAI Responses API request into Chat Completions format.
func ResponsesToOpenAIRequest(body []byte, model string, stream bool) ([]byte, error) {
	var in map[string]any
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, errors.New("invalid responses request JSON")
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
	if temp, ok := in["temperature"]; ok {
		out["temperature"] = temp
	}
	if topP, ok := in["top_p"]; ok {
		out["top_p"] = topP
	}
	if maxOut, ok := in["max_output_tokens"]; ok {
		out["max_tokens"] = maxOut
	}
	if r, ok := in["reasoning"].(map[string]any); ok {
		if eff, _ := r["effort"].(string); eff != "" {
			out["reasoning_effort"] = eff
		}
	}

	var msgs []map[string]any
	if instr, _ := in["instructions"].(string); strings.TrimSpace(instr) != "" {
		msgs = append(msgs, map[string]any{
			"role":    "system",
			"content": instr,
		})
	}

	seenCalls := map[string]bool{}
	switch inp := in["input"].(type) {
	case string:
		if inp != "" {
			msgs = append(msgs, map[string]any{"role": "user", "content": inp})
		}
	case []any:
		for _, rawItem := range inp {
			item, ok := rawItem.(map[string]any)
			if !ok {
				continue
			}
			itype, _ := item["type"].(string)
			switch itype {
			case "reasoning":
				// Input reasoning items are not replayed as Chat messages unless paired.
				continue
			case "message", "":
				role, _ := item["role"].(string)
				if role == "" {
					role = "user"
				}
				content := responsesContentToChat(item["content"])
				msgs = append(msgs, map[string]any{
					"role":    role,
					"content": content,
				})
			case "function_call":
				cid, _ := item["call_id"].(string)
				if cid == "" {
					cid, _ = item["id"].(string)
				}
				name, _ := item["name"].(string)
				args, _ := item["arguments"].(string)
				if args == "" {
					args = "{}"
				}
				seenCalls[cid] = true
				tc := map[string]any{
					"id":   cid,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": args,
					},
				}
				if len(msgs) > 0 && msgs[len(msgs)-1]["role"] == "assistant" {
					if tcs, ok := msgs[len(msgs)-1]["tool_calls"].([]map[string]any); ok {
						msgs[len(msgs)-1]["tool_calls"] = append(tcs, tc)
						continue
					}
				}
				msgs = append(msgs, map[string]any{
					"role":       "assistant",
					"content":    nil,
					"tool_calls": []map[string]any{tc},
				})
			case "function_call_output":
				cid, _ := item["call_id"].(string)
				outputStr := normalizeContentToString(item["output"])
				if outputStr == "" {
					if s, ok := item["output"].(string); ok {
						outputStr = s
					}
				}
				if !seenCalls[cid] {
					msgs = append(msgs, map[string]any{
						"role":    "user",
						"content": fmt.Sprintf("[Unpaired tool result %s]\n%s", cid, outputStr),
					})
					continue
				}
				msgs = append(msgs, map[string]any{
					"role":         "tool",
					"tool_call_id": cid,
					"content":      outputStr,
				})
			}
		}
	}

	if msgs == nil {
		msgs = []map[string]any{}
	}
	out["messages"] = msgs

	if rawTools, ok := in["tools"].([]any); ok && len(rawTools) > 0 {
		var chatTools []map[string]any
		for _, rt := range rawTools {
			tm, ok := rt.(map[string]any)
			if !ok {
				continue
			}
			ttype, _ := tm["type"].(string)
			switch {
			case ttype == "function":
				name, _ := tm["name"].(string)
				if name == "" {
					if fn, ok := tm["function"].(map[string]any); ok {
						chatTools = append(chatTools, map[string]any{"type": "function", "function": cloneMap(fn)})
					}
					continue
				}
				fnObj := map[string]any{
					"name":       name,
					"parameters": tm["parameters"],
				}
				if desc, _ := tm["description"].(string); desc != "" {
					fnObj["description"] = desc
				}
				chatTools = append(chatTools, map[string]any{
					"type":     "function",
					"function": fnObj,
				})
			case strings.HasPrefix(ttype, "web_search"), strings.HasPrefix(ttype, "tool_search"):
				chatTools = append(chatTools, cloneMap(tm))
			}
		}
		if len(chatTools) > 0 {
			out["tools"] = chatTools
		}
	}

	if tc, ok := in["tool_choice"]; ok {
		out["tool_choice"] = tc
	}
	return json.Marshal(out)
}

func responsesContentToChat(content any) any {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var textParts []string
		var hasNonText bool
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			t, _ := m["type"].(string)
			if t == "input_text" || t == "output_text" || t == "text" || t == "refusal" {
				if txt, _ := m["text"].(string); txt != "" {
					textParts = append(textParts, txt)
				} else if ref, _ := m["refusal"].(string); ref != "" {
					textParts = append(textParts, ref)
				}
			} else {
				hasNonText = true
			}
		}
		if !hasNonText {
			return strings.Join(textParts, "\n")
		}
		var parts []map[string]any
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			t, _ := m["type"].(string)
			switch t {
			case "input_text", "output_text", "text":
				parts = append(parts, map[string]any{"type": "text", "text": m["text"]})
			case "input_image":
				if urlStr, _ := m["image_url"].(string); urlStr != "" {
					parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": urlStr}})
				}
			default:
				parts = append(parts, cloneMap(m))
			}
		}
		return parts
	default:
		return ""
	}
}

// OpenAIToResponsesRequest translates a Chat Completions request into OpenAI Responses API format.
func OpenAIToResponsesRequest(body []byte, model string, stream bool) ([]byte, error) {
	var in map[string]any
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, errors.New("invalid chat request JSON")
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
	if eff, _ := in["reasoning_effort"].(string); eff != "" {
		out["reasoning"] = map[string]any{"effort": eff}
	}
	if mt, ok := in["max_tokens"]; ok {
		out["max_output_tokens"] = mt
	} else if mt, ok := in["max_completion_tokens"]; ok {
		out["max_output_tokens"] = mt
	}
	if temp, ok := in["temperature"]; ok {
		out["temperature"] = temp
	}

	var instructions []string
	var inputItems []map[string]any
	seenCalls := map[string]bool{}

	rawMsgs, _ := in["messages"].([]any)
	for _, rm := range rawMsgs {
		msg, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" || role == "developer" {
			if txt := normalizeContentToString(msg["content"]); txt != "" {
				instructions = append(instructions, txt)
			}
			continue
		}
		if role == "tool" {
			cid, _ := msg["tool_call_id"].(string)
			clamped := ClampCallID(cid)
			if !seenCalls[clamped] {
				// Repair orphan tool output into user text.
				txt := normalizeContentToString(msg["content"])
				inputItems = append(inputItems, map[string]any{
					"type":    "message",
					"role":    "user",
					"content": []any{map[string]any{"type": "input_text", "text": fmt.Sprintf("[Unpaired tool result %s]\n%s", clamped, txt)}},
				})
				continue
			}
			inputItems = append(inputItems, map[string]any{
				"type":    "function_call_output",
				"call_id": clamped,
				"output":  normalizeContentToString(msg["content"]),
			})
			continue
		}
		if role == "assistant" {
			if txt := normalizeContentToString(msg["content"]); txt != "" {
				inputItems = append(inputItems, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": []any{map[string]any{"type": "output_text", "text": txt}},
				})
			}
			if tcs, ok := msg["tool_calls"].([]any); ok {
				for _, rtc := range tcs {
					tc, ok := rtc.(map[string]any)
					if !ok {
						continue
					}
					cid := ClampCallID(fmt.Sprint(tc["id"]))
					seenCalls[cid] = true
					fn, _ := tc["function"].(map[string]any)
					name, _ := fn["name"].(string)
					args, _ := fn["arguments"].(string)
					if args == "" {
						args = "{}"
					}
					inputItems = append(inputItems, map[string]any{
						"type":      "function_call",
						"call_id":   cid,
						"name":      name,
						"arguments": args,
					})
				}
			}
			continue
		}
		txt := normalizeContentToString(msg["content"])
		inputItems = append(inputItems, map[string]any{
			"type":    "message",
			"role":    role,
			"content": []any{map[string]any{"type": "input_text", "text": txt}},
		})
	}

	if len(instructions) > 0 {
		out["instructions"] = strings.Join(instructions, "\n")
	}
	if inputItems == nil {
		inputItems = []map[string]any{}
	}
	out["input"] = inputItems

	if rawTools, ok := in["tools"].([]any); ok && len(rawTools) > 0 {
		var respTools []map[string]any
		for _, rt := range rawTools {
			tm, ok := rt.(map[string]any)
			if !ok {
				continue
			}
			if tm["type"] == "function" {
				if fn, ok := tm["function"].(map[string]any); ok {
					t := map[string]any{
						"type":       "function",
						"name":       fn["name"],
						"parameters": fn["parameters"],
					}
					if desc, _ := fn["description"].(string); desc != "" {
						t["description"] = desc
					}
					respTools = append(respTools, t)
					continue
				}
			}
			respTools = append(respTools, cloneMap(tm))
		}
		if len(respTools) > 0 {
			out["tools"] = respTools
		}
	}

	return json.Marshal(out)
}

// OpenAIToResponsesResponse translates a non-streaming Chat Completion response to OpenAI Responses format.
func OpenAIToResponsesResponse(raw []byte) ([]byte, error) {
	var in struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          *string `json:"content"`
				ReasoningContent string  `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Choices) == 0 {
		return nil, errors.New("invalid OpenAI response")
	}

	ch := in.Choices[0]
	var output []map[string]any
	if ch.Message.ReasoningContent != "" {
		output = append(output, map[string]any{
			"id":      "rs_1",
			"type":    "reasoning",
			"status":  "completed",
			"summary": []any{map[string]any{"type": "summary_text", "text": ch.Message.ReasoningContent}},
		})
	}
	outputText := ""
	if ch.Message.Content != nil && *ch.Message.Content != "" {
		outputText = *ch.Message.Content
		output = append(output, map[string]any{
			"id":     "msg_1",
			"type":   "message",
			"role":   "assistant",
			"status": "completed",
			"content": []any{
				map[string]any{"type": "output_text", "text": outputText, "annotations": []any{}},
			},
		})
	}
	for _, tc := range ch.Message.ToolCalls {
		cid := ClampCallID(tc.ID)
		args := tc.Function.Arguments
		if args == "" {
			args = "{}"
		}
		output = append(output, map[string]any{
			"id":        "fc_" + cid,
			"type":      "function_call",
			"call_id":   cid,
			"name":      tc.Function.Name,
			"arguments": args,
			"status":    "completed",
		})
	}

	status := "completed"
	if ch.FinishReason == "length" {
		status = "incomplete"
	}
	respID := in.ID
	if !strings.HasPrefix(respID, "resp_") {
		respID = "resp_" + respID
	}
	res := map[string]any{
		"id":         respID,
		"object":     "response",
		"created_at": 0,
		"model":      in.Model,
		"status":     status,
		"output":     output,
	}
	if outputText != "" {
		res["output_text"] = outputText
	}
	if in.Usage != nil {
		res["usage"] = map[string]any{
			"input_tokens":  in.Usage.PromptTokens,
			"output_tokens": in.Usage.CompletionTokens,
			"total_tokens":  in.Usage.TotalTokens,
		}
	}
	return json.Marshal(res)
}

// ResponsesToOpenAIResponse translates a non-streaming OpenAI Responses API response to Chat Completions.
func ResponsesToOpenAIResponse(raw []byte) ([]byte, error) {
	var in struct {
		ID     string `json:"id"`
		Model  string `json:"model"`
		Status string `json:"status"`
		Output []struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Summary   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"summary"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage *struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, errors.New("invalid Responses API response")
	}

	var textBuf, reasonBuf strings.Builder
	var toolCalls []map[string]any
	for _, item := range in.Output {
		switch item.Type {
		case "reasoning":
			for _, s := range item.Summary {
				reasonBuf.WriteString(s.Text)
			}
		case "message":
			for _, c := range item.Content {
				if c.Type == "output_text" || c.Type == "text" {
					textBuf.WriteString(c.Text)
				}
			}
		case "function_call":
			args := item.Arguments
			if args == "" {
				args = "{}"
			}
			toolCalls = append(toolCalls, map[string]any{
				"id":   item.CallID,
				"type": "function",
				"function": map[string]any{
					"name":      item.Name,
					"arguments": args,
				},
			})
		}
	}

	msg := map[string]any{"role": "assistant", "content": textBuf.String()}
	if len(toolCalls) > 0 && textBuf.Len() == 0 {
		msg["content"] = nil
	}
	if reasonBuf.Len() > 0 {
		msg["reasoning_content"] = reasonBuf.String()
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}

	finishReason := "stop"
	if in.Status == "incomplete" {
		finishReason = "length"
	} else if len(toolCalls) > 0 {
		finishReason = "tool_calls"
	}

	out := map[string]any{
		"id":      in.ID,
		"object":  "chat.completion",
		"created": 0,
		"model":   in.Model,
		"choices": []any{
			map[string]any{"index": 0, "message": msg, "finish_reason": finishReason},
		},
	}
	if in.Usage != nil {
		out["usage"] = map[string]any{
			"prompt_tokens":     in.Usage.InputTokens,
			"completion_tokens": in.Usage.OutputTokens,
			"total_tokens":      in.Usage.TotalTokens,
		}
	}
	return json.Marshal(out)
}

// openAIToResponsesStream translates Chat Completions SSE into Responses API SSE lifecycle events.
type openAIToResponsesStream struct {
	model              string
	respID             string
	seq                int
	created            bool
	outputIdx          int
	reasoningStarted   bool
	reasoningDone      bool
	reasoningText      strings.Builder
	msgStarted         bool
	msgDone            bool
	msgText            strings.Builder
	toolItems          map[int]*respToolItem
	awaitingUsage      bool
	pendingFinish      string
	completed          bool
	usage              map[string]any
}

type respToolItem struct {
	outputIdx int
	itemID    string
	callID    string
	name      string
	started   bool
	done      bool
	args      strings.Builder
}

// NewOpenAIToResponsesStream creates a stateful Chat Completions -> Responses API SSE translator.
func NewOpenAIToResponsesStream(model string) StreamTranslator {
	return &openAIToResponsesStream{
		model:     model,
		respID:    "resp_stream",
		toolItems: make(map[int]*respToolItem),
	}
}

func (s *openAIToResponsesStream) emit(evType string, payload map[string]any) []byte {
	payload["type"] = evType
	payload["sequence_number"] = s.seq
	s.seq++
	return formatSSE(evType, payload)
}

func (s *openAIToResponsesStream) closeReasoning() [][]byte {
	if !s.reasoningStarted || s.reasoningDone {
		return nil
	}
	s.reasoningDone = true
	txt := s.reasoningText.String()
	item := map[string]any{
		"id":      "rs_1",
		"type":    "reasoning",
		"status":  "completed",
		"summary": []any{map[string]any{"type": "summary_text", "text": txt}},
	}
	return [][]byte{
		s.emit("response.reasoning_summary_text.done", map[string]any{"item_id": "rs_1", "output_index": 0, "summary_index": 0, "text": txt}),
		s.emit("response.reasoning_summary_part.done", map[string]any{"item_id": "rs_1", "output_index": 0, "summary_index": 0, "part": map[string]any{"type": "summary_text", "text": txt}}),
		s.emit("response.output_item.done", map[string]any{"output_index": 0, "item": item}),
	}
}

func (s *openAIToResponsesStream) closeMessage(msgOutIdx int) [][]byte {
	if !s.msgStarted || s.msgDone {
		return nil
	}
	s.msgDone = true
	txt := s.msgText.String()
	part := map[string]any{"type": "output_text", "text": txt, "annotations": []any{}}
	item := map[string]any{
		"id":      "msg_1",
		"type":    "message",
		"role":    "assistant",
		"status":  "completed",
		"content": []any{part},
	}
	return [][]byte{
		s.emit("response.output_text.done", map[string]any{"item_id": "msg_1", "output_index": msgOutIdx, "content_index": 0, "text": txt}),
		s.emit("response.content_part.done", map[string]any{"item_id": "msg_1", "output_index": msgOutIdx, "content_index": 0, "part": part}),
		s.emit("response.output_item.done", map[string]any{"output_index": msgOutIdx, "item": item}),
	}
}

func (s *openAIToResponsesStream) emitCompleted() [][]byte {
	if s.completed {
		return nil
	}
	s.completed = true
	var out [][]byte
	out = append(out, s.closeReasoning()...)
	if s.msgStarted && !s.msgDone {
		msgIdx := 0
		if s.reasoningStarted {
			msgIdx = 1
		}
		out = append(out, s.closeMessage(msgIdx)...)
	}
	for _, ti := range s.toolItems {
		if ti.started && !ti.done {
			ti.done = true
			args := ti.args.String()
			if args == "" {
				args = "{}"
			}
			item := map[string]any{
				"id":        ti.itemID,
				"type":      "function_call",
				"call_id":   ti.callID,
				"name":      ti.name,
				"arguments": args,
				"status":    "completed",
			}
			out = append(out,
				s.emit("response.function_call_arguments.done", map[string]any{"item_id": ti.itemID, "output_index": ti.outputIdx, "arguments": args}),
				s.emit("response.output_item.done", map[string]any{"output_index": ti.outputIdx, "item": item}),
			)
		}
	}
	status := "completed"
	if s.pendingFinish == "length" {
		status = "incomplete"
	}
	resp := map[string]any{
		"id":         s.respID,
		"object":     "response",
		"created_at": 0,
		"model":      s.model,
		"status":     status,
		"output":     []any{},
	}
	if s.usage != nil {
		resp["usage"] = s.usage
	}
	out = append(out, s.emit("response.completed", map[string]any{"response": resp}))
	return out
}

func (s *openAIToResponsesStream) ProcessLine(line []byte) ([][]byte, error) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nil, nil
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	if bytes.Equal(data, []byte("[DONE]")) {
		if !s.completed {
			return s.emitCompleted(), nil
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
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil {
		return nil, nil
	}

	var out [][]byte
	if chunk.ID != "" && s.respID == "resp_stream" {
		s.respID = "resp_" + chunk.ID
	}
	if chunk.Model != "" {
		s.model = chunk.Model
	}
	if chunk.Usage != nil {
		s.usage = map[string]any{
			"input_tokens":  chunk.Usage.PromptTokens,
			"output_tokens": chunk.Usage.CompletionTokens,
			"total_tokens":  chunk.Usage.TotalTokens,
		}
		if s.awaitingUsage && !s.completed {
			out = append(out, s.emitCompleted()...)
			return out, nil
		}
	}

	if !s.created {
		s.created = true
		baseResp := map[string]any{"id": s.respID, "object": "response", "created_at": 0, "model": s.model, "status": "in_progress"}
		out = append(out,
			s.emit("response.created", map[string]any{"response": baseResp}),
			s.emit("response.in_progress", map[string]any{"response": baseResp}),
		)
	}
	if len(chunk.Choices) == 0 {
		return out, nil
	}
	ch := chunk.Choices[0]

	if ch.Delta.ReasoningContent != "" {
		if !s.reasoningStarted {
			s.reasoningStarted = true
			outIdx := s.outputIdx
			s.outputIdx++
			out = append(out,
				s.emit("response.output_item.added", map[string]any{
					"output_index": outIdx,
					"item":         map[string]any{"id": "rs_1", "type": "reasoning", "status": "in_progress", "summary": []any{}},
				}),
				s.emit("response.reasoning_summary_part.added", map[string]any{
					"item_id": "rs_1", "output_index": outIdx, "summary_index": 0,
					"part": map[string]any{"type": "summary_text", "text": ""},
				}),
			)
		}
		s.reasoningText.WriteString(ch.Delta.ReasoningContent)
		out = append(out, s.emit("response.reasoning_summary_text.delta", map[string]any{
			"item_id": "rs_1", "output_index": 0, "summary_index": 0, "delta": ch.Delta.ReasoningContent,
		}))
	}

	if ch.Delta.Content != "" {
		out = append(out, s.closeReasoning()...)
		if !s.msgStarted {
			s.msgStarted = true
			msgOutIdx := s.outputIdx
			s.outputIdx++
			out = append(out,
				s.emit("response.output_item.added", map[string]any{
					"output_index": msgOutIdx,
					"item":         map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}},
				}),
				s.emit("response.content_part.added", map[string]any{
					"item_id": "msg_1", "output_index": msgOutIdx, "content_index": 0,
					"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
				}),
			)
		}
		msgOutIdx := 0
		if s.reasoningStarted {
			msgOutIdx = 1
		}
		s.msgText.WriteString(ch.Delta.Content)
		out = append(out, s.emit("response.output_text.delta", map[string]any{
			"item_id": "msg_1", "output_index": msgOutIdx, "content_index": 0, "delta": ch.Delta.Content,
		}))
	}

	for _, tc := range ch.Delta.ToolCalls {
		out = append(out, s.closeReasoning()...)
		if s.msgStarted && !s.msgDone {
			msgIdx := 0
			if s.reasoningStarted {
				msgIdx = 1
			}
			out = append(out, s.closeMessage(msgIdx)...)
		}
		ti, ok := s.toolItems[tc.Index]
		if !ok {
			ti = &respToolItem{
				outputIdx: s.outputIdx,
				itemID:    fmt.Sprintf("fc_%d", tc.Index),
			}
			s.outputIdx++
			s.toolItems[tc.Index] = ti
		}
		if tc.ID != "" {
			ti.callID = ClampCallID(tc.ID)
		}
		if tc.Function.Name != "" {
			ti.name = tc.Function.Name
		}
		if !ti.started && (ti.callID != "" || ti.name != "") {
			ti.started = true
			out = append(out, s.emit("response.output_item.added", map[string]any{
				"output_index": ti.outputIdx,
				"item": map[string]any{
					"id": ti.itemID, "type": "function_call", "call_id": ti.callID,
					"name": ti.name, "arguments": "", "status": "in_progress",
				},
			}))
		}
		if tc.Function.Arguments != "" {
			ti.args.WriteString(tc.Function.Arguments)
			if ti.started {
				out = append(out, s.emit("response.function_call_arguments.delta", map[string]any{
					"item_id": ti.itemID, "output_index": ti.outputIdx, "delta": tc.Function.Arguments,
				}))
			}
		}
	}

	if ch.FinishReason != "" && !s.completed {
		s.pendingFinish = ch.FinishReason
		if s.usage != nil {
			out = append(out, s.emitCompleted()...)
		} else {
			s.awaitingUsage = true
		}
	}
	return out, nil
}

func (s *openAIToResponsesStream) Flush() ([][]byte, error) {
	if s.created && !s.completed {
		return s.emitCompleted(), nil
	}
	return nil, nil
}

// responsesToOpenAIStream translates Responses API SSE events into Chat Completions SSE chunks.
type responsesToOpenAIStream struct {
	model     string
	id        string
	roleSent  bool
	toolIndex int
	itemCalls map[string]int
	finished  bool
}

// NewResponsesToOpenAIStream creates a stateful Responses API -> Chat Completions SSE translator.
func NewResponsesToOpenAIStream(model string) StreamTranslator {
	return &responsesToOpenAIStream{
		model:     model,
		itemCalls: make(map[string]int),
	}
}

func (s *responsesToOpenAIStream) chunk(delta map[string]any, finishReason *string, usage map[string]any) []byte {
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

func (s *responsesToOpenAIStream) ProcessLine(line []byte) ([][]byte, error) {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nil, nil
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	var ev struct {
		Type     string `json:"type"`
		ItemID   string `json:"item_id"`
		Delta    string `json:"delta"`
		Response struct {
			ID     string `json:"id"`
			Model  string `json:"model"`
			Status string `json:"status"`
			Usage  *struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
				TotalTokens  int64 `json:"total_tokens"`
			} `json:"usage"`
		} `json:"response"`
		Item struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Name   string `json:"name"`
		} `json:"item"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return nil, nil
	}

	var out [][]byte
	switch ev.Type {
	case "response.created":
		if ev.Response.ID != "" {
			s.id = ev.Response.ID
		}
		if ev.Response.Model != "" {
			s.model = ev.Response.Model
		}
		if !s.roleSent {
			s.roleSent = true
			out = append(out, s.chunk(map[string]any{"role": "assistant"}, nil, nil))
		}
	case "response.reasoning_summary_text.delta":
		out = append(out, s.chunk(map[string]any{"reasoning_content": ev.Delta}, nil, nil))
	case "response.output_text.delta":
		out = append(out, s.chunk(map[string]any{"content": ev.Delta}, nil, nil))
	case "response.output_item.added":
		if ev.Item.Type == "function_call" {
			idx := s.toolIndex
			s.toolIndex++
			s.itemCalls[ev.Item.ID] = idx
			out = append(out, s.chunk(map[string]any{
				"tool_calls": []any{
					map[string]any{
						"index": idx,
						"id":    ev.Item.CallID,
						"type":  "function",
						"function": map[string]any{
							"name":      ev.Item.Name,
							"arguments": "",
						},
					},
				},
			}, nil, nil))
		}
	case "response.function_call_arguments.delta":
		idx := s.itemCalls[ev.ItemID]
		out = append(out, s.chunk(map[string]any{
			"tool_calls": []any{
				map[string]any{"index": idx, "function": map[string]any{"arguments": ev.Delta}},
			},
		}, nil, nil))
	case "response.completed", "response.incomplete":
		fr := "stop"
		if ev.Type == "response.incomplete" || ev.Response.Status == "incomplete" {
			fr = "length"
		} else if s.toolIndex > 0 {
			fr = "tool_calls"
		}
		var usage map[string]any
		if ev.Response.Usage != nil {
			usage = map[string]any{
				"prompt_tokens":     ev.Response.Usage.InputTokens,
				"completion_tokens": ev.Response.Usage.OutputTokens,
				"total_tokens":      ev.Response.Usage.TotalTokens,
			}
		}
		s.finished = true
		out = append(out, s.chunk(map[string]any{}, &fr, usage), formatSSE("", "[DONE]"))
	}
	return out, nil
}

func (s *responsesToOpenAIStream) Flush() ([][]byte, error) {
	if s.finished {
		return nil, nil
	}
	s.finished = true
	fr := "stop"
	if s.toolIndex > 0 {
		fr = "tool_calls"
	}
	return [][]byte{s.chunk(map[string]any{}, &fr, nil), formatSSE("", "[DONE]")}, nil
}

// Cross-format Claude <-> Responses composed via the OpenAI hub.

func ClaudeToResponsesRequest(body []byte, model string, stream bool, preserveCacheControl bool) ([]byte, error) {
	mid, err := ClaudeToOpenAIRequest(body, model, stream, preserveCacheControl)
	if err != nil {
		return nil, err
	}
	return OpenAIToResponsesRequest(mid, model, stream)
}

func ResponsesToClaudeRequest(body []byte, model string, stream bool, preserveCacheControl bool) ([]byte, error) {
	mid, err := ResponsesToOpenAIRequest(body, model, stream)
	if err != nil {
		return nil, err
	}
	return OpenAIToClaudeRequest(mid, model, stream, preserveCacheControl)
}

func ResponsesToClaudeResponse(raw []byte, requestedThinking *bool) ([]byte, error) {
	mid, err := ResponsesToOpenAIResponse(raw)
	if err != nil {
		return nil, err
	}
	return OpenAIToClaudeResponse(mid, requestedThinking)
}

func ClaudeToResponsesResponse(raw []byte) ([]byte, error) {
	mid, err := ClaudeToOpenAIResponse(raw)
	if err != nil {
		return nil, err
	}
	return OpenAIToResponsesResponse(mid)
}

func NewClaudeToResponsesStream(model string) StreamTranslator {
	return &ComposedStream{
		First:  NewClaudeToOpenAIStream(model),
		Second: NewOpenAIToResponsesStream(model),
	}
}

func NewResponsesToClaudeStream(model string, requestedThinking *bool) StreamTranslator {
	return &ComposedStream{
		First:  NewResponsesToOpenAIStream(model),
		Second: NewOpenAIToClaudeStream(model, requestedThinking),
	}
}
