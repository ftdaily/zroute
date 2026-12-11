package recovery

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestS3ArtifactsPrefixAndRoundtrip(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}

	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/test-bucket/")
		if r.URL.Path == "/test-bucket" || r.URL.Path == "/test-bucket/" {
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objects[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(b)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	art, err := NewS3Artifacts(context.Background(), mockS3.URL, "garage", "test-bucket", "ak", "sk")
	if err != nil {
		t.Fatal(err)
	}
	if !art.Ready(context.Background()) {
		t.Fatal("expected S3Artifacts to be ready")
	}

	if err := art.Put(context.Background(), "scope:digest1", []byte("secret-original"), time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if _, ok := objects["recovery/scope:digest1"]; !ok {
		t.Fatalf("expected object stored under recovery/ prefix, got keys: %v", objects)
	}

	got, err := art.Get(context.Background(), "scope:digest1")
	if err != nil || string(got) != "secret-original" {
		t.Fatalf("Get failed: %v %q", err, got)
	}

	if _, err := art.Get(context.Background(), "scope:missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Reject logs/ prefix or traversal.
	for _, bad := range []string{"logs/2026/01/01.ndjson.zst", "../etc/passwd", ""} {
		if err := art.Put(context.Background(), bad, []byte("x"), time.Now().Add(time.Minute)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for %q, got %v", bad, err)
		}
	}

	// Unreachable S3 returns Ready=false and ErrUnavailable.
	mockS3.Close()
	if art.Ready(context.Background()) {
		t.Fatal("expected Ready=false when S3 is closed")
	}
	if _, err := art.Get(context.Background(), "scope:digest1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable when S3 is closed, got %v", err)
	}
}
