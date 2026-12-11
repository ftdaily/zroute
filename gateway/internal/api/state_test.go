package api

import (
	"context"
	"crypto/sha256"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"
	"os"
	"testing"
	"time"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/httpx"
)

func TestValkeyRevisionFence(t *testing.T) {
	dsn, addr := os.Getenv("ZROUTE_TEST_POSTGRES_DSN"), os.Getenv("ZROUTE_TEST_VALKEY_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("isolated stores not configured")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{addr}, DisableCache: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	pg := auth.PGStore{Pool: pool}
	state := auth.ValkeyState{Client: client}
	hash := sha256.Sum256([]byte("fake-revision-test-secret"))
	k, err := pg.Create(ctx, auth.Key{ID: httpx.ID(), Name: "revision-test", Prefix: "test", Hash: hash[:], AllowedModels: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Delete(ctx, k.ID)
	s := auth.Service{Store: pg, State: state}
	if _, err = s.Lookup(ctx, hash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = state.Get(ctx, hash[:]); err != nil {
		t.Fatal("cache not filled", err)
	}
	k.Status = "banned"
	k, err = pg.Update(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.Lookup(ctx, hash[:])
	if err != nil || found.Status != "banned" {
		t.Fatal("stale revision allowed", err)
	}
	if err = state.Invalidate(ctx, hash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = state.Get(ctx, hash[:]); err == nil {
		t.Fatal("invalidation did not delete key")
	}
	down, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{addr}, DisableCache: true})
	if err != nil {
		t.Fatal(err)
	}
	down.Close()
	s.State = auth.ValkeyState{Client: down}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if k, err = s.Lookup(ctx, hash[:]); err != nil || k.Status != "banned" {
		t.Fatal("state failure did not fall back", err)
	}
}
