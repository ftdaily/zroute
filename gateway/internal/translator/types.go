package translator

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// StreamTranslator translates upstream SSE lines into downstream SSE frames.
type StreamTranslator interface {
	ProcessLine(line []byte) ([][]byte, error)
	Flush() ([][]byte, error)
}

// ComposedStream chains two StreamTranslators (first -> second) for cross-format streaming via the OpenAI hub.
type ComposedStream struct {
	First  StreamTranslator
	Second StreamTranslator
}

func (c *ComposedStream) ProcessLine(line []byte) ([][]byte, error) {
	midFrames, err := c.First.ProcessLine(line)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, frame := range midFrames {
		for _, subLine := range bytes.Split(frame, []byte("\n")) {
			if len(bytes.TrimSpace(subLine)) == 0 {
				continue
			}
			f2, err := c.Second.ProcessLine(subLine)
			if err != nil {
				return nil, err
			}
			out = append(out, f2...)
		}
	}
	return out, nil
}

func (c *ComposedStream) Flush() ([][]byte, error) {
	midFrames, err := c.First.Flush()
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, frame := range midFrames {
		for _, subLine := range bytes.Split(frame, []byte("\n")) {
			if len(bytes.TrimSpace(subLine)) == 0 {
				continue
			}
			f2, err := c.Second.ProcessLine(subLine)
			if err != nil {
				return nil, err
			}
			out = append(out, f2...)
		}
	}
	tail, err := c.Second.Flush()
	if err != nil {
		return nil, err
	}
	out = append(out, tail...)
	return out, nil
}

var invalidToolIDRe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)
var effortSuffixRe = regexp.MustCompile(`-(low|medium|high|xhigh)$`)

// SanitizeToolID normalizes a tool call ID to Anthropic's [a-zA-Z0-9_-] alphabet.
func SanitizeToolID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "tool_default"
	}
	return invalidToolIDRe.ReplaceAllString(id, "_")
}

// ClampCallID deterministically clamps call IDs longer than 64 characters to 64 chars.
func ClampCallID(id string) string {
	if len(id) <= 64 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return id[:55] + "_" + hex.EncodeToString(sum[:])[:8]
}

// StripEffortSuffix strips -(low|medium|high|xhigh) from a model name and returns (base, effort).
func StripEffortSuffix(model string) (string, string) {
	m := effortSuffixRe.FindStringSubmatch(model)
	if m == nil {
		return model, ""
	}
	return strings.TrimSuffix(model, m[0]), m[1]
}

// ParseJSONObject parses a JSON string into a map[string]any, falling back to an empty object.
func ParseJSONObject(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]any{}
	}
	var out map[string]any
	if json.Unmarshal([]byte(raw), &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}

// ClaudeStopReasonToOpenAI maps Anthropic stop_reason to OpenAI finish_reason.
func ClaudeStopReasonToOpenAI(reason string) string {
	switch reason {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default:
		if reason == "" {
			return "stop"
		}
		return "stop"
	}
}

// OpenAIFinishReasonToClaude maps OpenAI finish_reason to Anthropic stop_reason.
func OpenAIFinishReasonToClaude(reason string) string {
	switch reason {
	case "stop":
		return "end_turn"
	case "length":
		return "max_tokens"
	case "tool_calls", "function_call":
		return "tool_use"
	case "content_filter":
		return "refusal"
	default:
		return "end_turn"
	}
}

func formatSSE(event string, data any) []byte {
	var b []byte
	switch v := data.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		b, _ = json.Marshal(v)
	}
	if event != "" {
		return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, b))
	}
	return []byte(fmt.Sprintf("data: %s\n\n", b))
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	b, _ := json.Marshal(src)
	var dst map[string]any
	_ = json.Unmarshal(b, &dst)
	return dst
}
