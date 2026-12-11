package quota

import (
	"context"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"math"
	"net/http"
	"strconv"
	"time"
	"zroute/gateway/internal/httpx"
)

type Window struct {
	ConnectionID     string    `json:"connectionId"`
	Provider         string    `json:"provider"`
	Window           string    `json:"window"`
	LimitRequests    *int64    `json:"limitRequests"`
	LimitTokens      *int64    `json:"limitTokens"`
	UsedRequests     int64     `json:"usedRequests"`
	UsedTokens       int64     `json:"usedTokens"`
	ResetAt          time.Time `json:"resetAt"`
	SnapshotRequests bool      `json:"-"`
	SnapshotTokens   bool      `json:"-"`
}
type Usage struct{ Requests, Tokens int64 }
type Store interface {
	Upsert(context.Context, Window) error
	List(context.Context, string, string) ([]Window, error)
}
type Tracker struct{ Store Store }

func (t Tracker) Routes(r chi.Router) { r.Get("/api/usage/quota", t.read) }
func (t Tracker) read(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("connectionId")
	if id != "" && !httpx.UUID(id) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	provider := r.URL.Query().Get("provider")
	if !httpx.Text(provider, 0, 256) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if t.Store == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	rows, err := t.Store.List(r.Context(), provider, id)
	if err != nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	if rows == nil {
		rows = []Window{}
	}
	httpx.JSON(w, 200, map[string]any{"quotas": rows})
}
func quotaNumber(h http.Header, key string) (*int64, error) {
	v := h.Get(key)
	if v == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return nil, errors.New("invalid rate limit")
	}
	return &n, nil
}
func snapshot(h http.Header, resource string) (*int64, int64, bool, error) {
	prefix := "x-ratelimit-"
	limit, remaining := "limit-"+resource, "remaining-"+resource
	if h.Get("anthropic-ratelimit-"+resource+"-limit") != "" || h.Get("anthropic-ratelimit-"+resource+"-remaining") != "" {
		prefix = "anthropic-ratelimit-"
		limit, remaining = resource+"-limit", resource+"-remaining"
	}
	l, e := quotaNumber(h, prefix+limit)
	if e != nil {
		return nil, 0, false, e
	}
	r, e := quotaNumber(h, prefix+remaining)
	if e != nil {
		return nil, 0, false, e
	}
	if r == nil {
		return l, 0, false, nil
	}
	if l == nil || *r > *l {
		return nil, 0, false, errors.New("inconsistent rate limit")
	}
	return l, *l - *r, true, nil
}

// Observe accepts already-observed upstream metadata; it never calls a provider.
// The executor supplies the normalized persistent window, not a raw header value.
func (t Tracker) Observe(ctx context.Context, id, provider, window string, h http.Header, u Usage, now time.Time) error {
	if t.Store == nil {
		return errors.New("quota store unavailable")
	}
	if u.Requests < 0 || u.Tokens < 0 {
		return errors.New("invalid usage")
	}
	var end time.Time
	switch window {
	case "5h":
		end = now.Add(5 * time.Hour)
	case "daily":
		end = now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	case "weekly":
		end = now.Add(7 * 24 * time.Hour)
	case "monthly":
		end = time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	default:
		return errors.New("invalid quota window")
	}
	lr, ur, sr, err := snapshot(h, "requests")
	if err != nil {
		return err
	}
	lt, ut, st, err := snapshot(h, "tokens")
	if err != nil {
		return err
	}
	if !sr {
		ur = u.Requests
	}
	if !st {
		ut = u.Tokens
	}
	for _, key := range []string{"x-ratelimit-reset-requests", "x-ratelimit-reset-tokens", "anthropic-ratelimit-requests-reset", "anthropic-ratelimit-tokens-reset"} {
		raw := h.Get(key)
		if raw == "" {
			continue
		}
		var parsed time.Time
		if v, e := time.Parse(time.RFC3339Nano, raw); e == nil {
			parsed = v
		} else if d, e := time.ParseDuration(raw); e == nil && d >= 0 {
			parsed = now.Add(d)
		} else if seconds, e := strconv.ParseFloat(raw, 64); e == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds >= 0 && seconds < float64(math.MaxInt64/int64(time.Second)) {
			parsed = now.Add(time.Duration(seconds * float64(time.Second)))
		} else {
			return errors.New("invalid reset")
		}
		if !parsed.After(now) {
			return errors.New("expired reset")
		}
		// Header reset domains can differ from the normalized persistent window.
		// Validate them, but never shorten the shared expiry of usage counters.
	}
	return t.Store.Upsert(ctx, Window{ConnectionID: id, Provider: provider, Window: window, LimitRequests: lr, LimitTokens: lt, UsedRequests: ur, UsedTokens: ut, ResetAt: end, SnapshotRequests: sr, SnapshotTokens: st})
}

type PGStore struct{ Pool *pgxpool.Pool }

func (s PGStore) Upsert(ctx context.Context, w Window) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO provider_quotas(connection_id,"window",limit_requests,limit_tokens,used_requests,used_tokens,reset_at) VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT(connection_id,"window") DO UPDATE SET limit_requests=COALESCE(EXCLUDED.limit_requests,provider_quotas.limit_requests),limit_tokens=COALESCE(EXCLUDED.limit_tokens,provider_quotas.limit_tokens),
used_requests=CASE WHEN $8 THEN EXCLUDED.used_requests WHEN provider_quotas.reset_at<=now() THEN EXCLUDED.used_requests ELSE provider_quotas.used_requests+EXCLUDED.used_requests END,
used_tokens=CASE WHEN $9 THEN EXCLUDED.used_tokens WHEN provider_quotas.reset_at<=now() THEN EXCLUDED.used_tokens ELSE provider_quotas.used_tokens+EXCLUDED.used_tokens END,
reset_at=CASE WHEN $8 OR $9 OR provider_quotas.reset_at<=now() THEN EXCLUDED.reset_at ELSE provider_quotas.reset_at END,updated_at=now()`, w.ConnectionID, w.Window, w.LimitRequests, w.LimitTokens, w.UsedRequests, w.UsedTokens, w.ResetAt, w.SnapshotRequests, w.SnapshotTokens)
	return err
}
func (s PGStore) List(ctx context.Context, provider, id string) ([]Window, error) {
	rows, err := s.Pool.Query(ctx, `SELECT q.connection_id::text,c.provider_id,q."window",q.limit_requests,q.limit_tokens,q.used_requests,q.used_tokens,q.reset_at FROM provider_quotas q JOIN provider_connections c ON c.id=q.connection_id WHERE ($1='' OR c.provider_id=$1) AND ($2='' OR q.connection_id::text=$2) ORDER BY q.connection_id,q."window"`, provider, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Window{}
	for rows.Next() {
		var w Window
		if err = rows.Scan(&w.ConnectionID, &w.Provider, &w.Window, &w.LimitRequests, &w.LimitTokens, &w.UsedRequests, &w.UsedTokens, &w.ResetAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
