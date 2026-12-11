package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFrozenRegistry(t *testing.T) {
	r, err := Load("../../../contracts/registry/providers")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := r.Get("openai")
	if !ok || p.Archetype != "openai" || p.Auth.Header != "Authorization" {
		t.Fatal(p)
	}
	if _, ok = r.Get("anthropic"); !ok {
		t.Fatal("missing anthropic")
	}
}
func TestInvalidRegistryRejected(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{"id":"broken","archetype":"openai","baseUrl":"file:///etc/passwd"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("invalid provider accepted")
	}
}
func TestEndpointJoin(t *testing.T) {
	for _, tt := range []struct{ base, path, want string }{{"https://example.test/v1", "/messages", "https://example.test/v1/messages"}, {"https://example.test/v1", "/v1/messages?beta=true", "https://example.test/v1/messages?beta=true"}, {"https://example.test/v1/chat/completions", "/chat/completions", "https://example.test/v1/chat/completions"}} {
		got, err := Endpoint(tt.base, tt.path, "")
		if err != nil || got != tt.want {
			t.Fatal(got, err)
		}
	}
}
