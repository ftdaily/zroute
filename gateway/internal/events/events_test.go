package events

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSnapshotResyncHeartbeatAndDisconnect(t *testing.T) {
	for _, resume := range []bool{false, true} {
		stopped := make(chan struct{})
		h := Handler{HeartbeatInterval: time.Millisecond}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(stopped); h.ServeHTTP(w, r) }))
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		if resume {
			req.Header.Set("Last-Event-ID", "old-event")
		}
		res, e := srv.Client().Do(req)
		if e != nil {
			cancel()
			srv.Close()
			t.Fatal(e)
		}
		if res.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatal(res.Header)
		}
		reader := bufio.NewReader(res.Body)
		expected := []string{"snapshot", "heartbeat"}
		if resume {
			expected = []string{"resync_required", "snapshot", "heartbeat"}
		}
		for _, kind := range expected {
			fields := map[string]string{}
			for {
				line, e := reader.ReadString('\n')
				if e != nil {
					t.Fatal(e)
				}
				line = strings.TrimSuffix(line, "\n")
				if line == "" {
					break
				}
				pair := strings.SplitN(line, ": ", 2)
				if len(pair) == 2 {
					fields[pair[0]] = pair[1]
				}
			}
			var event Event
			if e = json.Unmarshal([]byte(fields["data"]), &event); e != nil {
				t.Fatal(e)
			}
			if event.Type != kind || fields["event"] != kind || event.ID == "" || fields["id"] != event.ID || event.OccurredAt.IsZero() {
				t.Fatalf("event %+v %v", event, fields)
			}
			if kind == "snapshot" && (event.Data.Nodes == nil || event.Data.Edges == nil) {
				t.Fatalf("snapshot %+v", event)
			}
		}
		cancel()
		res.Body.Close()
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("disconnect did not stop")
		}
		srv.Close()
	}
}
func TestHeartbeatRevalidatesAndCloses(t *testing.T) {
	called := make(chan struct{}, 1)
	checks := 0
	h := Handler{HeartbeatInterval: time.Millisecond, Revalidate: func(context.Context) error {
		checks++
		if checks == 1 {
			return nil
		}
		called <- struct{}{}
		return errors.New("revoked")
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	res, e := srv.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	select {
	case <-called:
	case <-ctx.Done():
		t.Fatal("no revalidation")
	}
}
