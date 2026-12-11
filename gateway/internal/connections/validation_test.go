package connections

import (
	"encoding/json"
	"testing"
)

func TestCredentialSchemaRejectsEmptyOptionalSecrets(t *testing.T) {
	for _, raw := range []string{`{"apiKey":"valid","refreshToken":""}`, `{"apiKey":"valid","accessToken":null}`, `{"APIKey":"valid"}`} {
		var c Credentials
		if err := json.Unmarshal([]byte(raw), &c); err == nil {
			t.Fatal("invalid credentials accepted", raw)
		}
	}
}
