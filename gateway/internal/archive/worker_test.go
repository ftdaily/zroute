package archive

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"zroute/gateway/internal/logs"
	"zroute/gateway/internal/recovery"
)

type memObjectStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	corrupt bool
	down    bool
}

func newMemObjectStore() *memObjectStore {
	return &memObjectStore{objects: make(map[string][]byte)}
}

func (m *memObjectStore) Ready(context.Context) bool { return !m.down }

func (m *memObjectStore) PutObject(_ context.Context, key string, body []byte) error {
	if err := ValidateArchiveKey(key); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = append([]byte(nil), body...)
	return nil
}

func (m *memObjectStore) GetObject(_ context.Context, key string) ([]byte, error) {
	if err := ValidateArchiveKey(key); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, ErrNotFound
	}
	out := append([]byte(nil), b...)
	if m.corrupt && len(out) > 0 {
		out[0] ^= 0xff
	}
	return out, nil
}

func (m *memObjectStore) HeadObject(_ context.Context, key string) (ObjectMeta, error) {
	if err := ValidateArchiveKey(key); err != nil {
		return ObjectMeta{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return ObjectMeta{}, ErrNotFound
	}
	return ObjectMeta{Key: key, Size: int64(len(b))}, nil
}

func (m *memObjectStore) ListObjects(_ context.Context, prefix string) ([]ObjectMeta, error) {
	if err := ValidateArchiveKey(prefix); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ObjectMeta
	for k, v := range m.objects {
		if strings.HasPrefix(k, prefix) {
			out = append(out, ObjectMeta{Key: k, Size: int64(len(v))})
		}
	}
	return out, nil
}

type mockBackend struct {
	mu         sync.Mutex
	partitions map[string][]logs.Record
	manifests  map[string]Manifest
	dropped    map[string]bool
}

func (b *mockBackend) EligiblePartitions(_ context.Context, currentMonth, cutoff time.Time) ([]Partition, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Partition
	for name := range b.partitions {
		if b.dropped[name] {
			continue
		}
		pm, err := ParsePartitionName(name)
		if err != nil {
			continue
		}
		if pm.Before(currentMonth) && !pm.AddDate(0, 1, 0).After(cutoff) {
			out = append(out, Partition{Name: name, PeriodMonth: pm})
		}
	}
	return out, nil
}

func (b *mockBackend) ReadPartition(_ context.Context, name string) ([]logs.Record, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]logs.Record(nil), b.partitions[name]...), nil
}

func (b *mockBackend) UpsertManifest(_ context.Context, m Manifest) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.manifests[m.PartitionName] = m
	return nil
}

func (b *mockBackend) UpdateManifestStatus(_ context.Context, name, status string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.manifests[name]
	m.Status = status
	b.manifests[name] = m
	return nil
}

func (b *mockBackend) DropPartition(_ context.Context, name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dropped[name] = true
	return nil
}

func TestArchiveWorkerRoundtrip(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	coldTime := time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC)
	hotTime := time.Date(2026, 6, 10, 8, 0, 0, 0, time.UTC)

	backend := &mockBackend{
		partitions: map[string][]logs.Record{
			"call_logs_2026_03": {
				{
					ID:          "11111111-1111-4111-8111-111111111111",
					CreatedAt:   coldTime,
					RequestID:   "req-cold-1",
					ProviderID:  "openai",
					RequestBody: json.RawMessage(`{"api_key":"sk-secret123456"}`),
				},
			},
			"call_logs_2026_06": {
				{
					ID:         "22222222-2222-4222-8222-222222222222",
					CreatedAt:  hotTime,
					RequestID:  "req-hot-1",
					ProviderID: "openai",
				},
			},
		},
		manifests: make(map[string]Manifest),
		dropped:   make(map[string]bool),
	}

	objs := newMemObjectStore()
	w := &ArchiveWorker{
		Backend:       backend,
		Objects:       objs,
		HotWindowDays: 30,
		Now:           func() time.Time { return now },
	}
	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}

	if !backend.dropped["call_logs_2026_03"] {
		t.Fatal("expected cold partition call_logs_2026_03 to be dropped")
	}
	if backend.dropped["call_logs_2026_06"] {
		t.Fatal("hot partition call_logs_2026_06 must not be dropped")
	}
	m, ok := backend.manifests["call_logs_2026_03"]
	if !ok || m.Status != "dropped" {
		t.Fatalf("expected manifest status dropped, got %+v", m)
	}
	if !strings.HasPrefix(m.ObjectKey, "logs/2026/03/") {
		t.Fatalf("expected logs/2026/03/ object key, got %s", m.ObjectKey)
	}

	raw, err := objs.GetObject(context.Background(), m.ObjectKey)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeNDJSONZstd(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].RequestID != "req-cold-1" {
		t.Fatalf("unexpected decoded records: %+v", decoded)
	}
	if strings.Contains(string(decoded[0].RequestBody), "sk-secret123456") {
		t.Fatal("expected archived record to be redacted")
	}
}

func TestArchiveWorkerVerificationFailureDoesNotDrop(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	backend := &mockBackend{
		partitions: map[string][]logs.Record{
			"call_logs_2026_03": {
				{
					ID:        "11111111-1111-4111-8111-111111111111",
					CreatedAt: time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC),
					RequestID: "req-1",
				},
			},
		},
		manifests: make(map[string]Manifest),
		dropped:   make(map[string]bool),
	}

	objs := newMemObjectStore()
	objs.corrupt = true // Corrupt read-back from S3.

	w := &ArchiveWorker{
		Backend:       backend,
		Objects:       objs,
		HotWindowDays: 30,
		Now:           func() time.Time { return now },
	}
	if err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("expected verification error on corrupted object")
	}
	if backend.dropped["call_logs_2026_03"] {
		t.Fatal("partition must NOT be dropped when verification fails")
	}
	if got := backend.manifests["call_logs_2026_03"].Status; got != "failed" {
		t.Fatalf("expected manifest status failed, got %q", got)
	}
}

func TestArchivePrefixIsolation(t *testing.T) {
	objs := newMemObjectStore()
	for _, forbidden := range []string{"recovery/tenant/abc", "../recovery/x", "other/key"} {
		if err := objs.PutObject(context.Background(), forbidden, []byte("x")); !errors.Is(err, ErrInvalidPrefix) {
			t.Fatalf("expected ErrInvalidPrefix for %q, got %v", forbidden, err)
		}
		if _, err := objs.GetObject(context.Background(), forbidden); !errors.Is(err, ErrInvalidPrefix) {
			t.Fatalf("expected ErrInvalidPrefix on GetObject for %q, got %v", forbidden, err)
		}
		if _, err := objs.ListObjects(context.Background(), forbidden); !errors.Is(err, ErrInvalidPrefix) {
			t.Fatalf("expected ErrInvalidPrefix on ListObjects for %q, got %v", forbidden, err)
		}
	}
}

func TestArchiveRoundtripPostgresAndGarage(t *testing.T) {
	pgDSN := os.Getenv("ZROUTE_TEST_POSTGRES_DSN")
	s3Endpoint := os.Getenv("ZROUTE_TEST_S3_ENDPOINT")
	if pgDSN == "" || s3Endpoint == "" {
		t.Skip("ZROUTE_TEST_POSTGRES_DSN or ZROUTE_TEST_S3_ENDPOINT not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, pgDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	s3Cfg := S3ConfigFromEnv(os.Getenv)
	s3Cfg.Endpoint = s3Endpoint
	s3Store, err := NewS3Store(ctx, s3Cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !s3Store.Ready(ctx) {
		t.Fatal("Garage S3 not ready")
	}

	// Verify recovery.S3Artifacts uses recovery/ prefix without colliding with logs/.
	recArt, err := recovery.NewS3Artifacts(ctx, s3Cfg.Endpoint, s3Cfg.Region, s3Cfg.Bucket, s3Cfg.AccessKey, s3Cfg.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := recArt.Put(ctx, "test-scope:deadbeef", []byte("original-payload"), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	gotRec, err := recArt.Get(ctx, "test-scope:deadbeef")
	if err != nil || string(gotRec) != "original-payload" {
		t.Fatalf("recovery S3Artifacts roundtrip failed: %v %q", err, gotRec)
	}

	// Ensure a cold partition (2024-01), insert a row, archive it, verify cold read via logs.PGStore.
	coldMonth := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `SELECT zroute_ensure_call_logs_partition($1::date)`, coldMonth); err != nil {
		t.Fatal(err)
	}
	recID := "33333333-3333-4333-8333-333333333333"
	recAt := time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC)
	pgLogs := logs.PGStore{Pool: pool, Archive: s3Store}
	if err := pgLogs.WriteBatch(ctx, []logs.Record{{
		ID:        recID,
		CreatedAt: recAt,
		RequestID: "req-garage-e2e",
	}}); err != nil {
		t.Fatal(err)
	}

	w := &ArchiveWorker{
		Backend:       PGBackend{Pool: pool},
		Objects:       s3Store,
		HotWindowDays: 30,
	}
	if err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	got, err := pgLogs.Get(ctx, recID, recAt)
	if err != nil {
		t.Fatalf("cold Get failed: %v", err)
	}
	if got.Source != "archive" || got.RequestID != "req-garage-e2e" {
		t.Fatalf("unexpected cold record: %+v", got)
	}
}
