package executor

import (
	"encoding/json"
	"errors"

	"zroute/gateway/internal/registry"
	"zroute/gateway/internal/translator"
)

func prepare(original map[string]json.RawMessage, source, target, model string, stream bool, p registry.Provider) ([]byte, error) {
	body := map[string]json.RawMessage{}
	for k, v := range original {
		body[k] = append([]byte(nil), v...)
	}
	body["model"], _ = json.Marshal(model)
	delete(body, "combo")
	if source != target {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		var translated []byte
		switch source + "->" + target {
		case "openai->claude":
			translated, err = translator.OpenAIToClaudeRequest(raw, model, stream, true)
		case "claude->openai":
			translated, err = translator.ClaudeToOpenAIRequest(raw, model, stream, true)
		case "openai-responses->openai":
			translated, err = translator.ResponsesToOpenAIRequest(raw, model, stream)
		case "openai->openai-responses":
			translated, err = translator.OpenAIToResponsesRequest(raw, model, stream)
		case "claude->openai-responses":
			translated, err = translator.ClaudeToResponsesRequest(raw, model, stream, true)
		case "openai-responses->claude":
			translated, err = translator.ResponsesToClaudeRequest(raw, model, stream, true)
		default:
			return nil, errors.New("unsupported format translation")
		}
		if err != nil {
			return nil, err
		}
		body = map[string]json.RawMessage{}
		if json.Unmarshal(translated, &body) != nil {
			return nil, errors.New("invalid translated request")
		}
	}
	if p.Streaming.StripOptions {
		delete(body, "stream_options")
	}
	if stream && p.Streaming.IncludeUsage {
		var options map[string]json.RawMessage
		if raw := body["stream_options"]; len(raw) > 0 {
			if json.Unmarshal(raw, &options) != nil {
				return nil, errors.New("invalid stream options")
			}
		}
		if options == nil {
			options = map[string]json.RawMessage{}
		}
		options["include_usage"] = json.RawMessage("true")
		body["stream_options"], _ = json.Marshal(options)
	}
	return json.Marshal(body)
}

func translateResponse(raw []byte, upstreamFormat, clientFormat string) ([]byte, error) {
	switch upstreamFormat + "->" + clientFormat {
	case "claude->openai":
		return translator.ClaudeToOpenAIResponse(raw)
	case "openai->claude":
		return translator.OpenAIToClaudeResponse(raw, nil)
	case "openai->openai-responses":
		return translator.OpenAIToResponsesResponse(raw)
	case "openai-responses->openai":
		return translator.ResponsesToOpenAIResponse(raw)
	case "claude->openai-responses":
		return translator.ClaudeToResponsesResponse(raw)
	case "openai-responses->claude":
		return translator.ResponsesToClaudeResponse(raw, nil)
	default:
		return nil, errors.New("unsupported response translation")
	}
}

func newStreamTranslator(upstreamFormat, clientFormat, model string) translator.StreamTranslator {
	switch upstreamFormat + "->" + clientFormat {
	case "claude->openai":
		return translator.NewClaudeToOpenAIStream(model)
	case "openai->claude":
		return translator.NewOpenAIToClaudeStream(model, nil)
	case "openai->openai-responses":
		return translator.NewOpenAIToResponsesStream(model)
	case "openai-responses->openai":
		return translator.NewResponsesToOpenAIStream(model)
	case "claude->openai-responses":
		return translator.NewClaudeToResponsesStream(model)
	case "openai-responses->claude":
		return translator.NewResponsesToClaudeStream(model, nil)
	default:
		return nil
	}
}
