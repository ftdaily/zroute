package httpx

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStrictJSONBoundary(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"name":"a","Name":"b"}`, `{"name":"a"} {}`, `{"name":"a","name":"b"}`} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		var dst struct {
			Name string `json:"name"`
		}
		if Decode(httptest.NewRecorder(), req, &dst) == nil {
			t.Fatalf("ambiguous JSON accepted: %s", raw)
		}
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"valid"}`))
	req.Header.Set("Content-Type", "application/json")
	var dst struct {
		Name string `json:"name"`
	}
	if err := Decode(httptest.NewRecorder(), req, &dst); err != nil {
		t.Fatal(err)
	}
}
