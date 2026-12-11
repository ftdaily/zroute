package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/registry"
)

type resolver struct{ plan Plan }

func (r resolver) Resolve(context.Context, string) (Plan, error) { return r.plan, nil }
func TestComboFallback(t *testing.T) {
	for _, success := range []bool{true, false} {
		t.Run(map[bool]string{true: "second_succeeds", false: "last_error"}[success], func(t *testing.T) {
			seen := []string{}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var v map[string]any
				_ = json.NewDecoder(r.Body).Decode(&v)
				m := v["model"].(string)
				seen = append(seen, m)
				if m == "second" && success {
					w.Write([]byte(`{"choices":[],"model":"second"}`))
					return
				}
				w.WriteHeader(503)
				w.Write([]byte(`{"error":{"code":"UPSTREAM_UNAVAILABLE","message":"` + m + `","requestId":"fake-id"}}`))
			}))
			defer up.Close()
			reg, _ := registry.Load("../../../contracts/registry/providers")
			box, _ := connections.NewCipher(bytes.Repeat([]byte{1}, 32))
			secret, _ := json.Marshal(connections.Credentials{APIKey: "fake"})
			id := "11111111-1111-4111-8111-111111111112"
			enc, _ := box.Encrypt(secret, id)
			e := Executor{Registry: reg, Connections: connStore{[]connections.Connection{{ID: id, ProviderID: "openai", Status: "active", AuthType: "api_key", Encrypted: enc, BaseURL: up.URL}}}, Cipher: box, Client: NewClient(true), Combos: resolver{Plan{ID: "11111111-1111-4111-8111-111111111113", Steps: []Step{{"openai", "first"}, {"openai", "second"}}}}}
			h := auth.Service{Store: keyStore{}}.Middleware(&e)
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"combo","messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Authorization", "Bearer fake")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			want := 503
			if success {
				want = 200
			}
			if w.Code != want || len(seen) != 2 || !strings.Contains(w.Body.String(), "second") {
				t.Fatal(w.Code, w.Body.String(), seen)
			}
		})
	}
}
