package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCCIdentityIsRequiredAndNoAutoRefresh(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/registry/providers/claude-code-compatible.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"missing", "auto-refresh", "bad-anchor", "bad-regex"} {
		t.Run(mode, func(t *testing.T) {
			var p map[string]any
			json.Unmarshal(raw, &p)
			i := p["identity"].(map[string]any)
			switch mode {
			case "missing":
				delete(p, "identity")
			case "auto-refresh":
				i["npmAutoRefresh"] = true
			case "bad-anchor":
				i["cch"].(map[string]any)["legacyAnchor"] = "x"
			case "bad-regex":
				i["cch"].(map[string]any)["hashViewEmptyModelRegex"] = "["
			}
			dir := t.TempDir()
			b, _ := json.Marshal(p)
			os.WriteFile(filepath.Join(dir, "cc.json"), b, 0600)
			if _, err = Load(dir); err == nil {
				t.Fatal("invalid identity accepted")
			}
		})
	}
}
