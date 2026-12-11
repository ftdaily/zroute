package events

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"zroute/gateway/internal/httpx"
)

type Node struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	State string `json:"state"`
}
type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type Data struct {
	Nodes *[]Node `json:"nodes,omitempty"`
	Edges *[]Edge `json:"edges,omitempty"`
}
type Event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	OccurredAt time.Time `json:"occurredAt"`
	Data       Data      `json:"data"`
}

// Handler is a topology stub with no replay history or provider-health claims.
// Mount behind admin middleware. Revalidate may close long-lived streams on revocation.
type Handler struct {
	HeartbeatInterval time.Duration
	Revalidate        func(context.Context) error
}

func (h Handler) Routes(r chi.Router) { r.Get("/api/events/topology", h.ServeHTTP) }
func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	last := r.Header.Get("Last-Event-ID")
	if len(r.Header.Values("Last-Event-ID")) > 1 || r.Header.Values("Last-Event-ID") != nil && !httpx.Text(last, 1, 256) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	if h.Revalidate != nil && h.Revalidate(r.Context()) != nil {
		httpx.Error(w, 503, "AUTH_STATE_UNAVAILABLE")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	emit := func(kind string, data Data) error {
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		event := Event{ID: httpx.ID(), Type: kind, OccurredAt: time.Now().UTC(), Data: data}
		raw, e := json.Marshal(event)
		if e != nil {
			return e
		}
		// Bound stalled clients even if their socket does not report a disconnect.
		_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, e = fmt.Fprintf(w, "event: %s\nid: %s\ndata: %s\n\n", event.Type, event.ID, raw); e != nil {
			return e
		}
		return controller.Flush()
	}
	if last != "" {
		if emit("resync_required", Data{}) != nil {
			return
		}
	}
	nodes := []Node{}
	edges := []Edge{}
	if emit("snapshot", Data{Nodes: &nodes, Edges: &edges}) != nil {
		return
	}
	interval := h.HeartbeatInterval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if h.Revalidate != nil && h.Revalidate(r.Context()) != nil {
				return
			}
			if emit("heartbeat", Data{}) != nil {
				return
			}
		}
	}
}
