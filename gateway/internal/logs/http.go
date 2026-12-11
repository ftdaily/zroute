package logs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"zroute/gateway/internal/httpx"
)

var ErrNotFound = errors.New("log not found")
var ErrArchiveUnavailable = errors.New("archive unavailable")

type Query struct {
	Limit                                int
	From, To, AfterTime                  time.Time
	AfterID, APIKeyID, RequestID, Source string
}
type Store interface {
	List(context.Context, Query) ([]Record, error)
	Get(context.Context, string, time.Time) (Record, error)
}
type Handler struct{ Store Store }

func (h Handler) Routes(r chi.Router) {
	r.Get("/api/usage/call-logs", h.list)
	r.Get("/api/usage/call-logs/{id}", h.get)
}
func (h Handler) failure(w http.ResponseWriter, e error) {
	if errors.Is(e, ErrNotFound) {
		httpx.Error(w, 404, "NOT_FOUND")
	} else {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
	}
}
func (h Handler) list(w http.ResponseWriter, r *http.Request) {
	q, e := parseQuery(r)
	if e != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		h.failure(w, ErrArchiveUnavailable)
		return
	}
	items, e := h.Store.List(r.Context(), q)
	if e != nil {
		h.failure(w, e)
		return
	}
	var cursor *string
	if len(items) > q.Limit {
		items = items[:q.Limit]
		last := items[len(items)-1]
		b, _ := json.Marshal(logCursor{last.CreatedAt, last.ID})
		v := base64.RawURLEncoding.EncodeToString(b)
		cursor = &v
	}
	if items == nil {
		items = []Record{}
	}
	for i := range items {
		src := items[i].Source
		items[i], e = Redact(items[i])
		if e != nil {
			h.failure(w, e)
			return
		}
		if src != "" {
			items[i].Source = src
		}
	}
	httpx.JSON(w, 200, map[string]any{"items": items, "nextCursor": cursor})
}
func (h Handler) get(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	at, e := time.Parse(time.RFC3339Nano, r.URL.Query().Get("createdAt"))
	if !httpx.UUID(id) || e != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		h.failure(w, ErrArchiveUnavailable)
		return
	}
	item, e := h.Store.Get(r.Context(), id, at.UTC())
	if e != nil {
		h.failure(w, e)
		return
	}
	src := item.Source
	item, e = Redact(item)
	if e != nil {
		h.failure(w, e)
		return
	}
	if src != "" {
		item.Source = src
	}
	httpx.JSON(w, 200, item)
}

type logCursor struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

func parseQuery(r *http.Request) (Query, error) {
	v := r.URL.Query()
	q := Query{Limit: 50, Source: "all"}
	invalid := errors.New("invalid query")
	if v.Has("limit") {
		n, e := strconv.Atoi(v.Get("limit"))
		if e != nil || n < 1 || n > 100 {
			return q, invalid
		}
		q.Limit = n
	}
	for key, p := range map[string]*time.Time{"from": &q.From, "to": &q.To} {
		if v.Has(key) {
			at, e := time.Parse(time.RFC3339Nano, v.Get(key))
			if e != nil {
				return q, invalid
			}
			*p = at.UTC()
		}
	}
	if !q.From.IsZero() && !q.To.IsZero() && !q.From.Before(q.To) {
		return q, invalid
	}
	if v.Has("source") {
		q.Source = v.Get("source")
		if q.Source != "all" && q.Source != "hot" && q.Source != "archive" {
			return q, invalid
		}
	}
	q.APIKeyID = v.Get("apiKeyId")
	if v.Has("apiKeyId") && !httpx.UUID(q.APIKeyID) {
		return q, invalid
	}
	q.RequestID = v.Get("requestId")
	if v.Has("requestId") && !httpx.Text(q.RequestID, 1, 256) {
		return q, invalid
	}
	if v.Has("cursor") {
		raw := v.Get("cursor")
		if len(raw) == 0 || len(raw) > 2048 {
			return q, invalid
		}
		b, e := base64.RawURLEncoding.DecodeString(raw)
		if e != nil {
			return q, invalid
		}
		var c logCursor
		if json.Unmarshal(b, &c) != nil || c.At.IsZero() || !httpx.UUID(c.ID) {
			return q, invalid
		}
		q.AfterTime = c.At.UTC()
		q.AfterID = c.ID
	}
	return q, nil
}
