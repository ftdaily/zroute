package executor

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"zroute/gateway/internal/registry"
)

func TestSnapshotProtection(t *testing.T) {
	raw := `{"model":"gpt-4o","messages":[{"role":"system","content":"EXACT  instructions"},{"role":"assistant","tool_calls":[{"id":"t","function":{"arguments":"{  \"x\":1}"}}],"content":null}],"tools":[{"type":"function","function":{"name":"safe","parameters":{"type":"object"}}}],"reasoning_signature":"signature"}`
	var observed Observation
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var got, want map[string]json.RawMessage
		_ = json.Unmarshal(b, &got)
		_ = json.Unmarshal([]byte(raw), &want)
		for _, k := range []string{"messages", "tools", "reasoning_signature"} {
			var a, c bytes.Buffer
			json.Compact(&a, got[k])
			json.Compact(&c, want[k])
			if !bytes.Equal(a.Bytes(), c.Bytes()) {
				t.Error("protected block changed", k)
			}
		}
		io.WriteString(w, `{"choices":[]}`)
	}))
	defer up.Close()
	h := makeHandler(t, up.URL, "openai")
	_ = observed
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(raw))
	req.Header.Set("Authorization", "Bearer fake")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestCrossFormatTextAndProtectedBlocks(t *testing.T) {
	p := registry.Provider{}
	body := map[string]json.RawMessage{"model": json.RawMessage(`"model"`), "messages": json.RawMessage(`[{"role":"system","content":"exact"},{"role":"user","content":"hi"}]`)}
	raw, err := prepare(body, "openai", "claude", "model", false, p)
	if err != nil || !bytes.Contains(raw, []byte(`"exact"`)) {
		t.Fatal(string(raw), err)
	}
	body["tools"] = json.RawMessage(`[{"name":"never drop"}]`)
	raw, err = prepare(body, "openai", "claude", "model", false, p)
	if err != nil || !bytes.Contains(raw, []byte(`"never drop"`)) {
		t.Fatal("dropped protected tools", string(raw), err)
	}
}
