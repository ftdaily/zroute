package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRequiredSchemaFields(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"id":"test","archetype":"openai","translatorFormat":"openai","baseUrl":"https://example.test","auth":{"type":"bearer","header":"Authorization"},"models":[]}`)
	os.WriteFile(filepath.Join(dir, "provider.json"), raw, 0600)
	if _, err := Load(dir); err == nil {
		t.Fatal("missing capabilities accepted")
	}
}
