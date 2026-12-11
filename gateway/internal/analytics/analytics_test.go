package analytics

import (
	"context"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
	"zroute/gateway/internal/httpx"
)

type readStore struct {
	q    Query
	rows []Aggregate
	err  error
}

func (s *readStore) List(_ context.Context, q Query) ([]Aggregate, error) {
	s.q = q
	return s.rows, s.err
}
func TestReadPaginationAndValidation(t *testing.T) {
	a := Aggregate{Day: "2026-12-01", APIKeyID: "00000000-0000-4000-8000-000000000001", ProviderID: "provider", Model: "model", Requests: 2, TokensIn: 7, TokensOut: 8}
	s := &readStore{rows: []Aggregate{a, a}}
	r := chi.NewRouter()
	Handler{Store: s}.Routes(r)
	for _, q := range []string{"?limit=101", "?cursor=bad", "?from=2026-12-02&to=2026-12-01", "?from=2026-12-01T00:00:00Z", "?apiKeyId=no", "?model="} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/analytics"+q, nil))
		if w.Code != 400 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/analytics?limit=1&from=2026-12-01&to=2026-12-03", nil))
	var out struct {
		Items      []Aggregate
		NextCursor *string
	}
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
		t.Fatal(e)
	}
	if w.Code != 200 || len(out.Items) != 1 || out.NextCursor == nil || out.Items[0].TokensIn != 7 {
		t.Fatalf("response %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/analytics?cursor="+*out.NextCursor, nil))
	if w.Code != 200 || s.q.After == nil || s.q.After.Model != "model" {
		t.Fatalf("cursor %d %+v", w.Code, s.q)
	}
}
func TestConcurrentPostgresUpsertAndCompositePagination(t *testing.T) {
	dsn := os.Getenv("ZROUTE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ZROUTE_TEST_POSTGRES_DSN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	key := httpx.ID()
	s := PGStore{Pool: pool}
	defer pool.Exec(context.Background(), `DELETE FROM analytics_usage WHERE api_key_id=$1::uuid`, key)
	a := Aggregate{Day: "2026-12-01", APIKeyID: key, ProviderID: "p", Model: "a", Requests: 1, TokensIn: 2, TokensOut: 3, TokensCached: 4, CostMicros: 5}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- s.Upsert(ctx, a) }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	rows, e := s.List(ctx, Query{Limit: 1, APIKeyID: key, From: "2026-12-01", To: "2026-12-02"})
	if e != nil || len(rows) != 1 {
		t.Fatalf("read %+v %v", rows, e)
	}
	got := rows[0]
	if got.Requests != 12 || got.TokensIn != 24 || got.TokensOut != 36 || got.TokensCached != 48 || got.CostMicros != 60 {
		t.Fatalf("lost update %+v", got)
	}
	a.Model = "b"
	if e = s.Upsert(ctx, a); e != nil {
		t.Fatal(e)
	}
	rows, e = s.List(ctx, Query{Limit: 1, APIKeyID: key, After: &got})
	if e != nil || len(rows) != 1 || rows[0].Model != "b" {
		t.Fatalf("next page %+v %v", rows, e)
	}
	rows, e = s.List(ctx, Query{Limit: 50, APIKeyID: key, From: "2026-11-01", To: "2026-12-01"})
	if e != nil || len(rows) != 0 {
		t.Fatalf("exclusive upper bound %+v %v", rows, e)
	}
}
func TestAggregateValidation(t *testing.T) {
	good := Aggregate{Day: "2026-12-01", APIKeyID: "00000000-0000-4000-8000-000000000001", ProviderID: "p", Model: "m", Requests: 1}
	if e := good.Validate(); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*Aggregate){func(a *Aggregate) { a.Requests = -1 }, func(a *Aggregate) { a.Day = "2026-02-30" }, func(a *Aggregate) { a.APIKeyID = "bad" }, func(a *Aggregate) { a.ProviderID = "" }, func(a *Aggregate) { a.ComboID = "bad" }} {
		a := good
		change(&a)
		if e := a.Validate(); e == nil {
			t.Fatalf("accepted %+v", a)
		}
	}
}
