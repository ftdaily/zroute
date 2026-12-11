package executor

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/registry"
)

func wireJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
func orderedJSON(body map[string]json.RawMessage, order []string) ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	seen := map[string]bool{}
	keys := append([]string(nil), order...)
	extra := []string{}
	for k := range body {
		if !contains(order, k) {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)
	for _, k := range keys {
		v, ok := body[k]
		if !ok || seen[k] {
			continue
		}
		if !json.Valid(v) {
			return nil, errors.New("invalid ordered body")
		}
		if len(seen) > 0 {
			out.WriteByte(',')
		}
		key, _ := wireJSON(k)
		out.Write(key)
		out.WriteByte(':')
		var compact bytes.Buffer
		if json.Compact(&compact, v) != nil {
			return nil, errors.New("invalid ordered value")
		}
		out.Write(compact.Bytes())
		seen[k] = true
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
func ccBody(payload []byte, p registry.Provider, session, account string) ([]byte, error) {
	i, err := p.Identity.Resolved()
	if err != nil || !p.Wire.Enabled {
		return nil, errors.New("CC identity unavailable")
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(payload, &body) != nil {
		return nil, errors.New("invalid CC body")
	}
	if p.Streaming.Force {
		body["stream"] = json.RawMessage("true")
	}
	if p.Streaming.StripOptions {
		delete(body, "stream_options")
	}
	// disableThinkingIfToolChoiceForced: delete thinking when tool_choice forces tool use.
	if rawTC, ok := body["tool_choice"]; ok {
		var tcStr string
		var tcObj map[string]any
		if json.Unmarshal(rawTC, &tcStr) == nil && tcStr == "any" {
			delete(body, "thinking")
		} else if json.Unmarshal(rawTC, &tcObj) == nil {
			if t, _ := tcObj["type"].(string); t == "any" || t == "tool" {
				delete(body, "thinking")
			}
		}
	}
	// enforceThinkingTemperature: pin temperature=1 and delete top_p when thinking is active.
	if rawTh, ok := body["thinking"]; ok {
		var th map[string]any
		if json.Unmarshal(rawTh, &th) == nil {
			if t, _ := th["type"].(string); t == "enabled" || t == "adaptive" {
				body["temperature"] = json.RawMessage("1")
				delete(body, "top_p")
			}
		}
	}
	var blocks []json.RawMessage
	if raw := body["system"]; len(raw) > 0 {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			b, _ := wireJSON(map[string]string{"type": "text", "text": text})
			blocks = append(blocks, b)
		} else if json.Unmarshal(raw, &blocks) != nil {
			return nil, errors.New("invalid system")
		}
	}
	billingPrefix := strings.Split(i.BillingHeaderTemplate, "{")[0]
	kept := blocks[:0]
	for _, block := range blocks {
		var text struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(block, &text) == nil && text.Type == "text" && ((p.Wire.Billing && strings.HasPrefix(text.Text, billingPrefix)) || (p.Wire.Sentinel && text.Text == i.SentinelSystemPrompt)) {
			continue
		}
		kept = append(kept, block)
	}
	blocks = kept
	placeholderValue := strings.Repeat("0", i.CCH.TokenWidth)
	billing := strings.NewReplacer("{version}", i.ClientVersion, "{buildRevision}", i.BuildRevision, "{entrypoint}", i.Entrypoint, "{cch}", placeholderValue).Replace(i.BillingHeaderTemplate)
	prefix := []json.RawMessage{}
	if p.Wire.Billing {
		b, _ := wireJSON(map[string]string{"type": "text", "text": billing})
		prefix = append(prefix, b)
	}
	if p.Wire.Sentinel {
		b, _ := wireJSON(map[string]string{"type": "text", "text": i.SentinelSystemPrompt})
		prefix = append(prefix, b)
	}
	blocks = append(prefix, blocks...)
	body["system"], _ = wireJSON(blocks)
	if p.Wire.Metadata {
		metadata := map[string]json.RawMessage{}
		if raw := body["metadata"]; len(raw) > 0 && json.Unmarshal(raw, &metadata) != nil {
			return nil, errors.New("invalid metadata")
		}
		if metadata == nil {
			metadata = map[string]json.RawMessage{}
		}
		device := sha256.Sum256([]byte(account))
		identity, _ := wireJSON(map[string]string{"device_id": hex.EncodeToString(device[:]), "account_uuid": account, "session_id": session})
		metadata["user_id"], _ = wireJSON(string(identity))
		body["metadata"], _ = wireJSON(metadata)
	}
	raw, err := orderedJSON(body, i.BodyFieldOrder)
	if err != nil || !p.Wire.Signing {
		return raw, err
	}
	return signCC(raw, i)
}
func signCC(raw []byte, i registry.Identity) ([]byte, error) {
	seed, e := strconv.ParseUint(i.CCH.SeedHex, 0, 64)
	if e != nil {
		return nil, e
	}
	mask, e := strconv.ParseUint(i.CCH.MaskHex, 0, 64)
	if e != nil {
		return nil, e
	}
	empty, e := regexp.Compile(i.CCH.EmptyModelRegex)
	if e != nil {
		return nil, e
	}
	strip, e := regexp.Compile(i.CCH.StripMaxTokensRegex)
	if e != nil {
		return nil, e
	}
	view := empty.ReplaceAll(raw, []byte(`"model":""`))
	view = strip.ReplaceAll(view, nil)
	token := fmt.Sprintf("%0*x", i.CCH.TokenWidth, xxhash64(view, seed)&mask)
	if len(token) != i.CCH.TokenWidth {
		return nil, errors.New("CCH mask exceeds token width")
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil {
		return nil, errors.New("invalid CCH body")
	}
	system := string(body["system"])
	targetKey := "system"
	anchor := strings.Index(system, i.CCH.SystemAnchor)
	if anchor < 0 {
		var field string
		if json.Unmarshal([]byte(i.CCH.LegacyAnchor[:len(i.CCH.LegacyAnchor)-2]), &field) == nil {
			if value, ok := body[field]; ok {
				system = string(value)
				targetKey = field
				anchor = 0
			}
		}
	}
	if anchor < 0 {
		return nil, errors.New("missing billing anchor")
	}
	at := strings.Index(system[anchor:], i.CCH.Placeholder)
	if at < 0 {
		return nil, errors.New("missing billing placeholder")
	}
	at += anchor
	placeholder := i.CCH.Placeholder
	zeros := strings.Repeat("0", i.CCH.TokenWidth)
	replacement := strings.Replace(placeholder, zeros, token, 1)
	if replacement == placeholder && token != zeros {
		return nil, errors.New("invalid CCH placeholder")
	}
	system = system[:at] + replacement + system[at+len(placeholder):]
	body[targetKey] = json.RawMessage(system)
	return orderedJSON(body, i.BodyFieldOrder)
}
func ccHeaders(req *http.Request, p registry.Provider, session string) error {
	i, err := p.Identity.Resolved()
	if err != nil {
		return err
	}
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	ua := strings.NewReplacer("{version}", i.ClientVersion, "{buildRevision}", i.BuildRevision, "{entrypoint}", i.Entrypoint).Replace(i.UserAgentTemplate)
	req.Header.Set("User-Agent", ua)
	s := i.Stainless
	for k, v := range map[string]string{"X-Stainless-Lang": s.Lang, "X-Stainless-Runtime": s.Runtime, "X-Stainless-Package-Version": s.PackageVersion, "X-Stainless-Runtime-Version": s.RuntimeVersion, "X-Stainless-OS": s.OS, "X-Stainless-Arch": s.Arch, "X-Stainless-Retry-Count": s.RetryCount, "X-Stainless-Timeout": s.TimeoutSeconds} {
		req.Header.Set(k, v)
	}
	req.Header.Set("X-Claude-Code-Session-Id", session)
	req.Header.Set("x-client-request-id", httpx.ID())
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("anthropic-beta", strings.Join(p.Beta.Static, ","))
	return nil
}
