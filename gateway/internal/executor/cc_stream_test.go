package executor

import (
	"bytes"
	"strings"
	"testing"
)

func TestCCAccumulatorPreservesToolsAndSignatures(t *testing.T) {
	s := `data: {"type":"message_start","message":{"id":"m","role":"assistant","usage":{"input_tokens":8}}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reason"}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed-proof"}}

data: {"type":"content_block_stop","index":0}

data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tool-id","name":"original_tool","input":{}}}

data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"x\":"}}

data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"1}"}}

data: {"type":"content_block_stop","index":1}

data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}

data: {"type":"message_stop"}

`
	out, err := accumulateCC(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`"signature":"signed-proof"`, `"name":"original_tool"`, `"input":{"x":1}`, `"stop_reason":"tool_use"`, `"input_tokens":8`, `"output_tokens":2`} {
		if !bytes.Contains(out, []byte(value)) {
			t.Fatal(value, string(out))
		}
	}
	if _, err = accumulateCC(strings.NewReader(strings.ReplaceAll(s, `data: {"type":"message_stop"}`, ""))); err == nil {
		t.Fatal("truncated stream accepted")
	}
}
func TestCCHModelAndMaxTokensDoNotChangeToken(t *testing.T) {
	r, _ := syntheticCC(t)
	p, _ := r.Get("cc")
	var token string
	for _, payload := range []string{`{"model":"a","max_tokens":1,"messages":[]}`, `{"model":"b","max_tokens":999,"messages":[]}`} {
		b, err := ccBody([]byte(payload), p, "session", "account")
		if err != nil {
			t.Fatal(err)
		}
		start := bytes.Index(b, []byte("cch="))
		got := string(b[start : start+len(p.Identity.CCH.Placeholder)])
		if token != "" && got != token {
			t.Fatal("hash view changed", token, got)
		}
		token = got
	}
}
