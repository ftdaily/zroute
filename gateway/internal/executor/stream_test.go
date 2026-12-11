package executor

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSSEFlushBeforeCompletion(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer up.Close()
	gateway := httptest.NewServer(makeHandler(t, up.URL, "openai"))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", gateway.URL+"/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer fake")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	defer res.Body.Close()
	buf := make([]byte, len("data: {\"choices\":[]}\n\n"))
	if _, err = io.ReadFull(res.Body, buf); err != nil {
		close(release)
		t.Fatal("buffered stream", err)
	}
	close(release)
	tail, _ := io.ReadAll(res.Body)
	if !bytes.Contains(tail, []byte("[DONE]")) {
		t.Fatal("missing terminal")
	}
}
func TestTransportRejectsPrivateAndPlaintext(t *testing.T) {
	client := NewClient(false)
	for _, url := range []string{"http://example.com/path", "https://127.0.0.1:1/", "https://169.254.169.254/"} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		res, err := client.Do(req)
		cancel()
		if err == nil {
			res.Body.Close()
			t.Fatal("unsafe target accepted", url)
		}
	}
}
