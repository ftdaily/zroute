package compression

import (
	"bytes"
	"context"
	"testing"
)

func TestPassthrough(t *testing.T) {
	b := []byte(" { \"messages\": [] }\n")
	d := Dispatcher{}
	for _, engine := range []string{"off", "caveman", "future"} {
		r := d.Compress(context.Background(), engine, b)
		if !bytes.Equal(r.Body, b) || r.Outcome == "APPLIED" {
			t.Fatal("modified original")
		}
		r.Body[0] = 'x'
		if b[0] != ' ' {
			t.Fatal("snapshot aliased")
		}
	}
}
