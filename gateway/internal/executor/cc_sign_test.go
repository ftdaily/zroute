package executor

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestCCHLegacyAnchorAndMessageIsolation(t *testing.T) {
	r, _ := syntheticCC(t)
	p, _ := r.Get("cc")
	i := p.Identity
	i.CCH.LegacyAnchor = `"legacy-billing":"`
	raw := []byte(`{"messages":[{"role":"user","content":"cch=00;"}],"legacy-billing":"fixture cch=00;"}`)
	signed, err := signCC(raw, i)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]json.RawMessage
	json.Unmarshal(signed, &v)
	if !bytes.Contains(v["messages"], []byte("cch=00;")) || bytes.Contains(v["legacy-billing"], []byte("cch=00;")) {
		t.Fatal("wrong signature target", string(signed))
	}
}
