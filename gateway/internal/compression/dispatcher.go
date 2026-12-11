package compression

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/httpx"
)

type Result struct {
	Body               []byte
	Outcome, Reference string
}
type Engine interface {
	Compress(context.Context, []byte) (Result, error)
}
type Dataplane interface {
	Compress(context.Context, *pb.CompressRequest) (*pb.CompressResponse, error)
}
type Recovery interface {
	Ready(context.Context) bool
	Save(context.Context, string, string, []byte) (string, error)
}
type Dispatcher struct {
	Dataplane Dataplane
	Recovery  Recovery
}
type Request struct {
	Engine            string
	Profile           string
	Body              []byte
	Tenant, Session   string
	AlreadyCompressed bool
	ContentType       string
}

func (d Dispatcher) Compress(ctx context.Context, engine string, original []byte) Result {
	return d.Apply(ctx, Request{Engine: engine, Body: original})
}
func (d Dispatcher) Apply(ctx context.Context, r Request) Result {
	result := Result{Body: append([]byte(nil), r.Body...), Outcome: "SKIPPED_POLICY"}
	if r.AlreadyCompressed || r.Engine == "" || r.Engine == "off" {
		return result
	}
	if r.Engine == "caveman" {
		return d.applyCaveman(ctx, r)
	}
	strategy, ok := map[string]pb.CompressionStrategy{"lite": pb.CompressionStrategy_COMPRESSION_STRATEGY_LITE, "tool-schema": pb.CompressionStrategy_COMPRESSION_STRATEGY_TOOL_SCHEMA, "session-dedup": pb.CompressionStrategy_COMPRESSION_STRATEGY_SESSION_DEDUP, "headroom": pb.CompressionStrategy_COMPRESSION_STRATEGY_HEADROOM, "rtk": pb.CompressionStrategy_COMPRESSION_STRATEGY_RTK}[r.Engine]
	if !ok {
		result.Outcome = "PASSTHROUGH_UNSUPPORTED"
		return result
	}
	if r.ContentType == "active_source_code" || r.ContentType == "recovery_response" || r.ContentType == "frozen_prefix" || r.Engine == "tool-schema" {
		return result
	}
	if d.Dataplane == nil {
		result.Outcome = "PASSTHROUGH_ERROR"
		return result
	}
	if httpx.ValidateJSON(r.Body) != nil {
		return result
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(r.Body, &body) != nil {
		return result
	}
	var messages []json.RawMessage
	if json.Unmarshal(body["messages"], &messages) != nil {
		return result
	}
	// Cached/frozen prefixes remain byte-identical, including their enclosing JSON.
	if bytes.Contains(r.Body, []byte(`"cache_control"`)) || bytes.Contains(r.Body, []byte(`"frozen"`)) {
		return result
	}
	changed := false
	for index, raw := range messages {
		var message map[string]json.RawMessage
		if json.Unmarshal(raw, &message) != nil {
			return result
		}
		var role, text string
		_ = json.Unmarshal(message["role"], &role)
		if role != "tool" || json.Unmarshal(message["content"], &text) != nil || text == "" || strings.Contains(text, "```") || bytes.Contains(raw, []byte(`"thinking"`)) || bytes.Contains(raw, []byte(`"reasoning_signature"`)) || bytes.Contains(raw, []byte(`"tool_calls"`)) {
			continue
		}
		// One isolated tool-result block per RPC. No prompt/tool-schema data is sent.
		candidate := map[string]any{"messages": []any{map[string]string{"role": "tool", "content": text}}}
		input, _ := json.Marshal(candidate)
		if r.Engine == "rtk" || r.Engine == "session-dedup" {
			if d.Recovery == nil || r.Tenant == "" || r.Session == "" || !d.Recovery.Ready(ctx) {
				return result
			}
			ref, err := d.Recovery.Save(ctx, r.Tenant, r.Session, []byte(text))
			if err != nil {
				result.Outcome = "PASSTHROUGH_ERROR"
				return result
			}
			result.Reference = ref
		}
		response, err := d.Dataplane.Compress(ctx, &pb.CompressRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Strategy: strategy, Body: input})
		if err != nil || response == nil {
			result.Outcome = "PASSTHROUGH_ERROR"
			return result
		}
		if response.Outcome != pb.Outcome_OUTCOME_APPLIED {
			switch response.Outcome {
			case pb.Outcome_OUTCOME_PASSTHROUGH_UNSUPPORTED:
				result.Outcome = "PASSTHROUGH_UNSUPPORTED"
			case pb.Outcome_OUTCOME_SKIPPED_POLICY:
				continue
			case pb.Outcome_OUTCOME_PASSTHROUGH_ERROR:
				result.Outcome = "PASSTHROUGH_ERROR"
			default:
				result.Outcome = "PASSTHROUGH_ERROR"
			}
			return result
		}
		if httpx.ValidateJSON(response.Body) != nil {
			result.Outcome = "PASSTHROUGH_ERROR"
			return result
		}
		var transformed struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(response.Body, &transformed) != nil || len(transformed.Messages) != 1 || transformed.Messages[0].Role != "tool" {
			result.Outcome = "PASSTHROUGH_ERROR"
			return result
		}
		after := transformed.Messages[0].Content
		if after == "" || len(after) >= len(text) {
			continue
		}
		message["content"], _ = json.Marshal(after)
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
