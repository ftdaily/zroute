package logs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type memorySink struct {
	mu      sync.Mutex
	records []Record
	batches int
	entered chan struct{}
	release chan struct{}
	fail    error
}

func (s *memorySink) WriteBatch(ctx context.Context, rs []Record) error {
	if s.entered != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, rs...)
	s.batches++
	return s.fail
}
func TestWriterBoundsTimeoutFlushAndErrors(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	s := &memorySink{entered: entered, release: release, fail: errors.New("persistence failed")}
	w := NewWriter(s, Config{Capacity: 1, BatchSize: 1, FlushInterval: time.Hour})
	if e := w.Submit(context.Background(), Record{RequestID: "first"}); e != nil {
		t.Fatal(e)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no batch flush")
	}
	if e := w.Submit(context.Background(), Record{RequestID: "second"}); e != nil {
		t.Fatal(e)
	}
	if e := w.Submit(context.Background(), Record{RequestID: "third"}); !errors.Is(e, ErrFull) {
		t.Fatalf("full %v", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := w.Close(ctx); !errors.Is(e, context.Canceled) {
		t.Fatalf("timeout %v", e)
	}
	close(release)
	if e := w.Close(context.Background()); e == nil || e.Error() != "persistence failed" {
		t.Fatalf("failure %v", e)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) != 2 {
		t.Fatalf("drain %d", len(s.records))
	}
}
func TestWriterTickerAndValidation(t *testing.T) {
	s := &memorySink{entered: make(chan struct{}, 1), release: make(chan struct{})}
	close(s.release)
	w := NewWriter(s, Config{FlushInterval: time.Millisecond, MaxRecordBytes: 512})
	defer w.Close(context.Background())
	for _, r := range []Record{{RequestID: "bad", RequestBody: json.RawMessage(`[]`)}, {RequestID: "bad", ID: "not-uuid"}, {RequestID: "bad", RequestBody: json.RawMessage(`{"x":1,"x":2}`)}, {RequestID: strings.Repeat("a", 513)}} {
		if e := w.Submit(context.Background(), r); !errors.Is(e, ErrInvalid) {
			t.Fatalf("invalid accepted %v", e)
		}
	}
	if e := w.Submit(context.Background(), Record{RequestID: "timer"}); e != nil {
		t.Fatal(e)
	}
	select {
	case <-s.entered:
	case <-time.After(time.Second):
		t.Fatal("ticker did not flush")
	}
}
func TestConcurrentSubmitCloseDrainsAccepted(t *testing.T) {
	s := &memorySink{}
	w := NewWriter(s, Config{Capacity: 32, BatchSize: 7})
	var wg sync.WaitGroup
	accepted := make(chan struct{}, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := w.Submit(context.Background(), Record{RequestID: "concurrent"}); e == nil {
				accepted <- struct{}{}
			} else if !errors.Is(e, ErrFull) && !errors.Is(e, ErrClosed) {
				t.Errorf("submit %v", e)
			}
		}()
	}
	if e := w.Close(context.Background()); e != nil {
		t.Fatal(e)
	}
	wg.Wait()
	close(accepted)
	count := 0
	for range accepted {
		count++
	}
	if len(s.records) != count {
		t.Fatalf("accepted %d persisted %d", count, len(s.records))
	}
}
func TestRedactCredentialURLsAndRepeatedTokens(t *testing.T) {
	r, e := Redact(Record{RequestBody: json.RawMessage(`{"url":"https://alice:opaque-password@example.test/v1?access_token=query-private", "echo":"query-private opaque-password", "free":"Bearer standalone-secret", "copy":"standalone-secret"}`)})
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"opaque-password", "query-private", "standalone-secret"} {
		if strings.Contains(string(r.RequestBody), secret) {
			t.Fatalf("leak %s in %s", secret, r.RequestBody)
		}
	}
}
func TestWriterRedactsSnapshotsAndDrains(t *testing.T) {
	sink := &memorySink{}
	w := NewWriter(sink, Config{Capacity: 4, BatchSize: 3, FlushInterval: time.Hour})
	body := json.RawMessage(`{"authorization":"Bearer hidden-value","nested":{"api_key":"opaque-123"},"text":"opaque-123 and Bearer another-secret", "url":"https://example.test/?api_key=url-secret&safe=yes","token":"opaque-token","copy":"opaque-token","provider":"sk-proj-abcdefghi"}`)
	h := http.Header{"Cookie": []string{"session=private-cookie"}, "X-Api-Key": []string{"provider-private"}}
	if err := w.Submit(context.Background(), Record{RequestID: "req-1", RequestBody: body, RequestHeaders: h, ResponseBody: json.RawMessage(`{"text":"provider-private session=private-cookie"}`)}); err != nil {
		t.Fatal(err)
	}
	body[0] = '!'
	h.Set("X-Api-Key", "mutated")
	if err := w.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.records) != 1 {
		t.Fatalf("records %d", len(sink.records))
	}
	r := sink.records[0]
	raw, _ := json.Marshal(r)
	for _, secret := range []string{"hidden-value", "opaque-123", "another-secret", "url-secret", "opaque-token", "sk-proj-abcdefghi", "provider-private", "private-cookie", "mutated"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("leaked %s: %s", secret, raw)
		}
	}
	if r.ID == "" || r.CreatedAt.IsZero() || r.Source != "postgres" || r.RequestID != "req-1" {
		t.Fatalf("identity %+v", r)
	}
	if !strings.Contains(string(raw), "safe=yes") {
		t.Fatal("safe URL data lost")
	}
	if err := w.Submit(context.Background(), Record{RequestID: "late"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
