package executor

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"zroute/gateway/internal/registry"
)

func TestCCReplacesExistingIdentityOnly(t *testing.T) {
	r, err := registry.Load("../../../contracts/registry/providers")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Get("cc")
	fixture, err := os.ReadFile("../../../harness/fixtures/sanitized/cc_compatible_stream.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Request json.RawMessage `json:"request"`
	}
	json.Unmarshal(fixture, &f)
	out, err := ccBody(f.Request, p, "session", "account")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	json.Unmarshal(out, &body)
	var blocks []map[string]any
	json.Unmarshal(body["system"], &blocks)
	if len(blocks) != 2 {
		t.Fatal("duplicate billing/sentinel identity", string(body["system"]))
	}
	want := strings.NewReplacer("{version}", p.Identity.ClientVersion, "{buildRevision}", p.Identity.BuildRevision, "{entrypoint}", p.Identity.Entrypoint).Replace(p.Identity.BillingHeaderTemplate)
	prefix := strings.Split(want, "{cch}")[0]
	if !strings.HasPrefix(blocks[0]["text"].(string), prefix) || blocks[1]["text"] != p.Identity.SentinelSystemPrompt {
		t.Fatal(blocks)
	}
	payload, _ := json.Marshal(map[string]any{"model": "m", "messages": []any{}, "system": []any{map[string]any{"type": "text", "text": "EXACT instructions", "cache_control": map[string]string{"type": "ephemeral"}}}})
	out, err = ccBody(payload, p, "session", "account")
	if err != nil || !bytes.Contains(out, []byte(`"cache_control":{"type":"ephemeral"}`)) || !bytes.Contains(out, []byte("EXACT instructions")) {
		t.Fatal(string(out), err)
	}
}
