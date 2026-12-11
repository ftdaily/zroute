package executor

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

func accumulateCC(reader io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(reader, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 {
		return nil, errors.New("CC response exceeded limit")
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), 4<<20)
	message := map[string]any{}
	blocks := map[int]map[string]any{}
	partial := map[int]string{}
	done := false
	started := false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event struct {
			Type    string         `json:"type"`
			Index   int            `json:"index"`
			Message map[string]any `json:"message"`
			Block   map[string]any `json:"content_block"`
			Delta   map[string]any `json:"delta"`
			Usage   map[string]any `json:"usage"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
			return nil, errors.New("invalid CC event")
		}
		switch event.Type {
		case "error":
			return nil, errors.New("upstream CC stream error")
		case "message_start":
			message = event.Message
			started = true
		case "content_block_start":
			if event.Index < 0 || event.Index > 10000 || event.Block == nil {
				return nil, errors.New("invalid CC block")
			}
			blocks[event.Index] = event.Block
		case "content_block_delta":
			b, ok := blocks[event.Index]
			if !ok {
				return nil, errors.New("delta without block")
			}
			kind, _ := event.Delta["type"].(string)
			field := ""
			switch kind {
			case "text_delta":
				field = "text"
			case "thinking_delta":
				field = "thinking"
			case "signature_delta":
				field = "signature"
			case "input_json_delta":
				s, _ := event.Delta["partial_json"].(string)
				partial[event.Index] += s
				continue
			default:
				return nil, errors.New("unsupported CC delta")
			}
			s, _ := event.Delta[field].(string)
			before, _ := b[field].(string)
			b[field] = before + s
		case "content_block_stop":
			if s := partial[event.Index]; s != "" {
				var input any
				if json.Unmarshal([]byte(s), &input) != nil {
					return nil, errors.New("invalid tool input")
				}
				blocks[event.Index]["input"] = input
			} else if b, ok := blocks[event.Index]; ok && b["type"] == "tool_use" && b["input"] == nil {
				b["input"] = map[string]any{}
			}
		case "message_delta":
			for k, v := range event.Delta {
				message[k] = v
			}
			u, _ := message["usage"].(map[string]any)
			if u == nil {
				u = map[string]any{}
			}
			for k, v := range event.Usage {
				u[k] = v
			}
			message["usage"] = u
		case "message_stop":
			done = true
		case "ping":
		default:
			return nil, errors.New("unsupported CC event")
		}
	}
	if scanner.Err() != nil || !done || !started {
		return nil, errors.New("incomplete CC stream")
	}
	content := []any{}
	for n := 0; n < len(blocks); n++ {
		b, ok := blocks[n]
		if !ok {
			return nil, errors.New("noncontiguous CC content")
		}
		content = append(content, b)
	}
	message["content"] = content
	message["type"] = "message"
	return json.Marshal(message)
}
