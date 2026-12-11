package executor

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCCFixtureStreamAndAccumulation(t *testing.T) {
	raw, err := os.ReadFile("../../../harness/fixtures/sanitized/cc_compatible_stream.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Request json.RawMessage `json:"request"`
		Mock    struct {
			Events []string `json:"sse_events"`
		} `json:"mock_upstream"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, stream := range []bool{true, false} {
		t.Run(map[bool]string{true: "stream", false: "accumulate"}[stream], func(t *testing.T) {
			called := false
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				payload, _ := io.ReadAll(r.Body)
				var body map[string]json.RawMessage
				_ = json.Unmarshal(payload, &body)
				if string(body["stream"]) != "true" {
					t.Error("CC upstream must stream")
				}
				if r.Header.Get("User-Agent") == "" || r.Header.Get("X-Stainless-Package-Version") == "" {
					t.Error("missing registry identity")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range fixture.Mock.Events {
					_, _ = io.WriteString(w, event)
					w.(http.Flusher).Flush()
				}
			}))
			defer up.Close()
			h := makeHandler(t, up.URL, "claude-code-compatible")
			var input map[string]json.RawMessage
			_ = json.Unmarshal(fixture.Request, &input)
			input["model"] = json.RawMessage(`"cc/claude-sonnet-4-6"`)
			input["stream"], _ = json.Marshal(stream)
			request, _ := json.Marshal(input)
			req := httptest.NewRequest("POST", "/v1/messages", bytes.NewReader(request))
			req.Header.Set("Authorization", "Bearer fake-inference-key")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if !called || w.Code != 200 {
				t.Fatal("CC executor not reached", w.Code, w.Body.String())
			}
			if stream {
				if w.Body.String() != strings.Join(fixture.Mock.Events, "") {
					t.Fatal("CC SSE changed")
				}
			} else {
				var result struct {
					Type    string                                  `json:"type"`
					Content []struct{ Type, Text, Thinking string } `json:"content"`
					Usage   map[string]int64                        `json:"usage"`
				}
				if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Type != "message" || len(result.Content) != 2 || result.Content[0].Thinking != "Checking." || result.Content[1].Text != "All green." || result.Usage["output_tokens"] != 4 {
					t.Fatal("bad accumulation", w.Body.String())
				}
			}
		})
	}
}
