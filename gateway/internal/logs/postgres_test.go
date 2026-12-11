package logs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"zroute/gateway/internal/analytics"
	"zroute/gateway/internal/httpx"
)

// Opt-in against a disposable database already initialized with 001_baseline.sql.
func TestPostgresLogAnalyticsAtomicityAndArchive(t *testing.T) {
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
	now := time.Now().UTC().Truncate(time.Microsecond)
	status := int64(200)
	tokens := int64(7)
	r := Record{ID: httpx.ID(), CreatedAt: now, RequestID: "m6-test-" + key, APIKeyID: key, ModelResolved: "test-model", ProviderID: "test-provider", StatusCode: &status, TokensIn: &tokens, CompressionOutcome: "PASSTHROUGH_UNSUPPORTED", RequestBody: json.RawMessage(`{"x-api-key":"db-secret","safe":true}`)}
	defer pool.Exec(context.Background(), `DELETE FROM call_logs WHERE api_key_id=$1::uuid`, key)
	defer pool.Exec(context.Background(), `DELETE FROM analytics_usage WHERE api_key_id=$1::uuid`, key)
	s := PGStore{Pool: pool}
	if e = s.WriteBatch(ctx, []Record{r, r}); e != nil {
		t.Fatal(e)
	}
	got, e := s.Get(ctx, r.ID, r.CreatedAt)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(got.RequestBody), "db-secret") || got.CompressionOutcome != "PASSTHROUGH_UNSUPPORTED" {
		t.Fatalf("stored %+v", got)
	}
	a, e := (analytics.PGStore{Pool: pool}).List(ctx, analytics.Query{Limit: 50, APIKeyID: key})
	if e != nil || len(a) != 1 || a[0].Requests != 1 || a[0].TokensIn != 7 {
		t.Fatalf("aggregate %+v %v", a, e)
	}
	// A valid first insert followed by an overflow must roll back both the log and aggregate.
	bad := r
	bad.ID = httpx.ID()
	huge := int64(1<<63 - 1)
	bad.TokensIn = &huge
	if e = s.WriteBatch(ctx, []Record{bad}); e == nil {
		t.Fatal("expected aggregate overflow")
	}
	if _, e = s.Get(ctx, bad.ID, bad.CreatedAt); !errors.Is(e, ErrNotFound) {
		t.Fatalf("non-atomic log %v", e)
	}
	rows, e := s.List(ctx, Query{Limit: 1, APIKeyID: key, Source: "hot", From: now.Add(-time.Second), To: now.Add(time.Second)})
	if e != nil || len(rows) != 1 {
		t.Fatalf("hot list %v %v", rows, e)
	}
	archiveID := httpx.ID()
	month := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	_, e = pool.Exec(ctx, `INSERT INTO archive_manifests(id,partition_name,period_month,object_key,sha256,record_count,bytes,status) VALUES($1::uuid,$2,$3,$4,$5,1,1,'dropped')`, archiveID, "m6_test_"+key, month, "unused", strings.Repeat("0", 64))
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(context.Background(), `DELETE FROM archive_manifests WHERE id=$1::uuid`, archiveID)
	if _, e = s.List(ctx, Query{Limit: 50, Source: "all", From: month, To: month.AddDate(0, 1, 0)}); !errors.Is(e, ErrArchiveUnavailable) {
		t.Fatalf("archive list %v", e)
	}
	if _, e = s.Get(ctx, httpx.ID(), month.Add(time.Hour)); !errors.Is(e, ErrArchiveUnavailable) {
		t.Fatalf("archive detail %v", e)
	}
}
