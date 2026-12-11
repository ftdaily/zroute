package logs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

type mockArchiveReader struct {
	data map[string][]byte
	err  error
}

func (m mockArchiveReader) GetObject(_ context.Context, key string) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	b, ok := m.data[key]
	if !ok {
		return nil, errors.New("not found")
	}
	return b, nil
}

func encodeTestArchive(t *testing.T, recs []Record) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	enc, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = enc.Write(b)
		_, _ = enc.Write([]byte("\n"))
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	out := buf.Bytes()
	sum := sha256.Sum256(out)
	return out, hex.EncodeToString(sum[:])
}

func TestReadArchiveRecordsAndOutage503(t *testing.T) {
	at := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	compressed, sum := encodeTestArchive(t, []Record{
		{
			ID:                 "11111111-1111-4111-8111-111111111111",
			CreatedAt:          at,
			RequestID:          "req-arch-1",
			APIKeyID:           "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			CompressionOutcome: "applied",
			RequestBody:        json.RawMessage(`{"api_key":"sk-secret123456"}`),
		},
		{
			ID:        "22222222-2222-4222-8222-222222222222",
			CreatedAt: at.Add(time.Minute),
			RequestID: "req-arch-2",
			APIKeyID:  "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		},
	})

	manifests := []archiveManifest{{ObjectKey: "logs/2026/02/01.ndjson.zst", SHA256: sum}}
	reader := mockArchiveReader{data: map[string][]byte{"logs/2026/02/01.ndjson.zst": compressed}}

	recs, err := readArchiveRecords(context.Background(), reader, manifests, Query{
		APIKeyID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
	})
	if err != nil {
		t.Fatalf("readArchiveRecords failed: %v", err)
	}
	if len(recs) != 1 || recs[0].Source != "archive" || recs[0].RequestID != "req-arch-1" {
		t.Fatalf("unexpected archived records: %+v", recs)
	}
	if strings.Contains(string(recs[0].RequestBody), "sk-secret123456") {
		t.Fatal("expected cold log read to redact secrets")
	}

	// Outage / nil reader must return ErrArchiveUnavailable.
	if _, err := readArchiveRecords(context.Background(), nil, manifests, Query{}); !errors.Is(err, ErrArchiveUnavailable) {
		t.Fatalf("expected ErrArchiveUnavailable for nil reader, got %v", err)
	}
	if _, err := readArchiveRecords(context.Background(), mockArchiveReader{err: errors.New("s3 down")}, manifests, Query{}); !errors.Is(err, ErrArchiveUnavailable) {
		t.Fatalf("expected ErrArchiveUnavailable on S3 error, got %v", err)
	}

	// Handler returns 503 when store returns ErrArchiveUnavailable for source=archive.
	h := Handler{Store: outageLogStore{}}
	req := httptest.NewRequest(http.MethodGet, "/api/usage/call-logs?source=archive", nil)
	w := httptest.NewRecorder()
	h.list(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected HTTP 503 on archive outage, got %d", w.Code)
	}
}

type outageLogStore struct{}

func (outageLogStore) List(context.Context, Query) ([]Record, error) {
	return nil, ErrArchiveUnavailable
}
func (outageLogStore) Get(context.Context, string, time.Time) (Record, error) {
	return Record{}, ErrArchiveUnavailable
}
