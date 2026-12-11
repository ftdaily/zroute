package analytics

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"zroute/gateway/internal/httpx"
)

type Aggregate struct {
	Day          string `json:"day"`
	APIKeyID     string `json:"apiKeyId"`
	ProviderID   string `json:"providerId"`
	Model        string `json:"model"`
	ComboID      string `json:"comboId"`
	Requests     int64  `json:"requests"`
	TokensIn     int64  `json:"tokensIn"`
	TokensOut    int64  `json:"tokensOut"`
	TokensCached int64  `json:"tokensCached"`
	CostMicros   int64  `json:"costMicros"`
}

func (a Aggregate) Validate() error {
	if _, e := time.Parse(time.DateOnly, a.Day); e != nil {
		return errors.New("invalid aggregate day")
	}
	if !httpx.UUID(a.APIKeyID) || !httpx.Text(a.ProviderID, 1, 256) || !httpx.Text(a.Model, 1, 256) || a.ComboID != "" && !httpx.UUID(a.ComboID) {
		return errors.New("invalid aggregate dimensions")
	}
	if a.Requests < 0 || a.TokensIn < 0 || a.TokensOut < 0 || a.TokensCached < 0 || a.CostMicros < 0 {
		return errors.New("invalid aggregate counts")
	}
	return nil
}

const upsertSQL = `INSERT INTO analytics_usage(day,api_key_id,provider_id,model,combo_id,requests,tokens_in,tokens_out,tokens_cached,cost_micros)
 VALUES($1::date,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(day,api_key_id,provider_id,model,combo_id) DO UPDATE SET
 requests=analytics_usage.requests+EXCLUDED.requests,
 tokens_in=analytics_usage.tokens_in+EXCLUDED.tokens_in,
 tokens_out=analytics_usage.tokens_out+EXCLUDED.tokens_out,
 tokens_cached=analytics_usage.tokens_cached+EXCLUDED.tokens_cached,
 cost_micros=analytics_usage.cost_micros+EXCLUDED.cost_micros`

// Upsert participates in the caller's transaction, so a log and its usage commit together.
func Upsert(ctx context.Context, tx pgx.Tx, a Aggregate) error {
	if e := a.Validate(); e != nil {
		return e
	}
	if tx == nil {
		return errors.New("analytics transaction unavailable")
	}
	_, e := tx.Exec(ctx, upsertSQL, a.Day, a.APIKeyID, a.ProviderID, a.Model, a.ComboID, a.Requests, a.TokensIn, a.TokensOut, a.TokensCached, a.CostMicros)
	return e
}

type PGStore struct{ Pool *pgxpool.Pool }

func (s PGStore) Upsert(ctx context.Context, a Aggregate) error {
	if e := a.Validate(); e != nil {
		return e
	}
	if s.Pool == nil {
		return errors.New("analytics unavailable")
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(context.Background())
	if e = Upsert(ctx, tx, a); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

type Query struct {
	Limit                                 int
	From, To, APIKeyID, ProviderID, Model string
	After                                 *Aggregate
}
type Store interface {
	List(context.Context, Query) ([]Aggregate, error)
}

func (s PGStore) List(ctx context.Context, q Query) ([]Aggregate, error) {
	if s.Pool == nil {
		return nil, errors.New("analytics unavailable")
	}
	var after Aggregate
	if q.After != nil {
		after = *q.After
	}
	rows, e := s.Pool.Query(ctx, `SELECT day::text,api_key_id::text,provider_id,model,combo_id,requests,tokens_in,tokens_out,tokens_cached,cost_micros
 FROM analytics_usage WHERE ($1::date IS NULL OR day >= $1::date) AND ($2::date IS NULL OR day < $2::date)
 AND ($3::uuid IS NULL OR api_key_id=$3::uuid) AND ($4::text='' OR provider_id=$4) AND ($5::text='' OR model=$5)
 AND ($6::date IS NULL OR (day,api_key_id,provider_id,model,combo_id)>($6::date,$7::uuid,$8::text,$9::text,$10::text))
 ORDER BY day,api_key_id,provider_id,model,combo_id LIMIT $11`, optional(q.From), optional(q.To), optional(q.APIKeyID), q.ProviderID, q.Model, optional(after.Day), optional(after.APIKeyID), after.ProviderID, after.Model, after.ComboID, q.Limit+1)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Aggregate{}
	for rows.Next() {
		var a Aggregate
		if e = rows.Scan(&a.Day, &a.APIKeyID, &a.ProviderID, &a.Model, &a.ComboID, &a.Requests, &a.TokensIn, &a.TokensOut, &a.TokensCached, &a.CostMicros); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type Handler struct{ Store Store }

func (h Handler) Routes(r chi.Router) {
	r.Get("/api/usage/analytics", h.list)
	r.Get("/api/usage/history", h.list)
}
func (h Handler) list(w http.ResponseWriter, r *http.Request) {
	q, e := parseQuery(r)
	if e != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	items, e := h.Store.List(r.Context(), q)
	if e != nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	var cursor *string
	if len(items) > q.Limit {
		items = items[:q.Limit]
		a := items[len(items)-1]
		a.Requests = 0
		a.TokensIn = 0
		a.TokensOut = 0
		a.TokensCached = 0
		a.CostMicros = 0
		raw, _ := json.Marshal(a)
		v := base64.RawURLEncoding.EncodeToString(raw)
		cursor = &v
	}
	if items == nil {
		items = []Aggregate{}
	}
	httpx.JSON(w, 200, map[string]any{"items": items, "nextCursor": cursor})
}
func parseQuery(r *http.Request) (Query, error) {
	v := r.URL.Query()
	q := Query{Limit: 50}
	invalid := errors.New("invalid analytics query")
	if v.Has("limit") {
		n, e := strconv.Atoi(v.Get("limit"))
		if e != nil || n < 1 || n > 100 {
			return q, invalid
		}
		q.Limit = n
	}
	q.From = v.Get("from")
	q.To = v.Get("to")
	for _, key := range []string{"from", "to"} {
		if v.Has(key) {
			if _, e := time.Parse(time.DateOnly, v.Get(key)); e != nil {
				return q, invalid
			}
		}
	}
	if q.From != "" && q.To != "" && q.From >= q.To {
		return q, invalid
	}
	q.APIKeyID = v.Get("apiKeyId")
	if v.Has("apiKeyId") && !httpx.UUID(q.APIKeyID) {
		return q, invalid
	}
	q.ProviderID = v.Get("providerId")
	q.Model = v.Get("model")
	for _, key := range []string{"providerId", "model"} {
		if v.Has(key) && !httpx.Text(v.Get(key), 1, 256) {
			return q, invalid
		}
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
		var a Aggregate
		if json.Unmarshal(b, &a) != nil || a.Validate() != nil {
			return q, invalid
		}
		q.After = &a
	}
	return q, nil
}
