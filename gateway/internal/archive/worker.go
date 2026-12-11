package archive

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/zstd"
	"zroute/gateway/internal/logs"
)

var partitionRe = regexp.MustCompile(`^call_logs_([0-9]{4})_([0-9]{2})$`)

// Partition identifies a monthly call_logs_YYYY_MM partition.
type Partition struct {
	Name        string
	PeriodMonth time.Time
}

// Manifest mirrors a row in public.archive_manifests.
type Manifest struct {
	PartitionName string
	PeriodMonth   time.Time
	ObjectKey     string
	SHA256        string
	RecordCount   int64
	Bytes         int64
	Status        string
}

// Backend abstracts PostgreSQL partition and manifest operations for ArchiveWorker.
type Backend interface {
	EligiblePartitions(ctx context.Context, currentMonth, cutoff time.Time) ([]Partition, error)
	ReadPartition(ctx context.Context, partitionName string) ([]logs.Record, error)
	UpsertManifest(ctx context.Context, m Manifest) error
	UpdateManifestStatus(ctx context.Context, partitionName, status string) error
	DropPartition(ctx context.Context, partitionName string) error
}

// ArchiveWorker exports cold monthly call_logs partitions to Garage S3 as verified .ndjson.zst objects.
type ArchiveWorker struct {
	Backend       Backend
	Objects       ObjectStore
	HotWindowDays int
	Now           func() time.Time
}

// RunOnce exports, verifies, and drops all eligible cold partitions.
func (w *ArchiveWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.Backend == nil || w.Objects == nil || !w.Objects.Ready(ctx) {
		return ErrUnavailable
	}
	hotDays := w.HotWindowDays
	if hotDays < 1 {
		hotDays = 30
	}
	nowFn := w.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn().UTC()
	currentMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Duration(hotDays) * 24 * time.Hour)

	parts, err := w.Backend.EligiblePartitions(ctx, currentMonth, cutoff)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if err := w.archivePartition(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

func (w *ArchiveWorker) archivePartition(ctx context.Context, p Partition) error {
	if _, err := ParsePartitionName(p.Name); err != nil {
		return err
	}
	records, err := w.Backend.ReadPartition(ctx, p.Name)
	if err != nil {
		return err
	}

	compressed, sumHex, err := EncodeNDJSONZstd(records)
	if err != nil {
		return err
	}

	objectKey := fmt.Sprintf("logs/%04d/%02d/01.ndjson.zst", p.PeriodMonth.UTC().Year(), p.PeriodMonth.UTC().Month())
	if err := ValidateArchiveKey(objectKey); err != nil {
		return err
	}

	if err := w.Objects.PutObject(ctx, objectKey, compressed); err != nil {
		return err
	}

	manifest := Manifest{
		PartitionName: p.Name,
		PeriodMonth:   p.PeriodMonth.UTC(),
		ObjectKey:     objectKey,
		SHA256:        sumHex,
		RecordCount:   int64(len(records)),
		Bytes:         int64(len(compressed)),
		Status:        "exported",
	}
	if err := w.Backend.UpsertManifest(ctx, manifest); err != nil {
		return err
	}

	if err := w.verifyObject(ctx, objectKey, sumHex, int64(len(compressed)), int64(len(records))); err != nil {
		_ = w.Backend.UpdateManifestStatus(ctx, p.Name, "failed")
		return err
	}

	if err := w.Backend.UpdateManifestStatus(ctx, p.Name, "verified"); err != nil {
		return err
	}
	if err := w.Backend.DropPartition(ctx, p.Name); err != nil {
		return err
	}
	return w.Backend.UpdateManifestStatus(ctx, p.Name, "dropped")
}

func (w *ArchiveWorker) verifyObject(ctx context.Context, key, expectedSHA256 string, expectedBytes, expectedCount int64) error {
	meta, err := w.Objects.HeadObject(ctx, key)
	if err != nil {
		return fmt.Errorf("head archive object %s: %w", key, err)
	}
	if meta.Size != expectedBytes {
		return fmt.Errorf("archive size mismatch for %s: got %d want %d", key, meta.Size, expectedBytes)
	}
	got, err := w.Objects.GetObject(ctx, key)
	if err != nil {
		return fmt.Errorf("get archive object %s: %w", key, err)
	}
	sum := sha256.Sum256(got)
	if hex.EncodeToString(sum[:]) != expectedSHA256 {
		return fmt.Errorf("archive sha256 mismatch for %s", key)
	}
	decoded, err := DecodeNDJSONZstd(got)
	if err != nil {
		return fmt.Errorf("archive zstd decode failed for %s: %w", key, err)
	}
	if int64(len(decoded)) != expectedCount {
		return fmt.Errorf("archive record count mismatch for %s: got %d want %d", key, len(decoded), expectedCount)
	}
	return nil
}

// ParsePartitionName validates call_logs_YYYY_MM and returns its UTC first-of-month time.
func ParsePartitionName(name string) (time.Time, error) {
	m := partitionRe.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, fmt.Errorf("invalid partition name %q", name)
	}
	t, err := time.Parse("2006_01", m[1]+"_"+m[2])
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC), nil
}

// EncodeNDJSONZstd serializes records as NDJSON, compresses with zstd, and returns bytes + hex SHA-256.
func EncodeNDJSONZstd(records []logs.Record) ([]byte, string, error) {
	var buf bytes.Buffer
	enc, err := zstd.NewWriter(&buf)
	if err != nil {
		return nil, "", err
	}
	for _, r := range records {
		redacted, err := logs.Redact(r)
		if err != nil {
			_ = enc.Close()
			return nil, "", err
		}
		line, err := json.Marshal(redacted)
		if err != nil {
			_ = enc.Close()
			return nil, "", err
		}
		if _, err := enc.Write(line); err != nil {
			_ = enc.Close()
			return nil, "", err
		}
		if _, err := enc.Write([]byte("\n")); err != nil {
			_ = enc.Close()
			return nil, "", err
		}
	}
	if err := enc.Close(); err != nil {
		return nil, "", err
	}
	out := buf.Bytes()
	sum := sha256.Sum256(out)
	return out, hex.EncodeToString(sum[:]), nil
}

// DecodeNDJSONZstd decompresses a zstd-compressed NDJSON stream into log records.
func DecodeNDJSONZstd(compressed []byte) ([]logs.Record, error) {
	dec, err := zstd.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer dec.Close()

	reader := bufio.NewReader(dec)
	var out []logs.Record
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var r logs.Record
			if uerr := json.Unmarshal(line, &r); uerr != nil {
				return nil, uerr
			}
			out = append(out, r)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	return out, nil
}

// PGBackend implements Backend against PostgreSQL 16.
type PGBackend struct {
	Pool *pgxpool.Pool
}

const pgColumns = `id::text,created_at,COALESCE(request_id,''),COALESCE(api_key_id::text,''),COALESCE(model_requested,''),COALESCE(model_resolved,''),COALESCE(provider_id,''),COALESCE(connection_id::text,''),COALESCE(combo_id::text,''),status_code,latency_ms,ttft_ms,tokens_in,tokens_out,tokens_cached,COALESCE(cache_status,''),COALESCE(compression_outcome,''),compression_bytes_saved,COALESCE(error_code,''),request_body,response_body`

func (b PGBackend) EligiblePartitions(ctx context.Context, currentMonth, cutoff time.Time) ([]Partition, error) {
	if b.Pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := b.Pool.Query(ctx, `SELECT c.relname
FROM pg_inherits i
JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class p ON p.oid = i.inhparent
JOIN pg_namespace n ON n.oid = p.relnamespace
WHERE n.nspname = 'public'
  AND p.relname = 'call_logs'
  AND c.relname ~ '^call_logs_[0-9]{4}_[0-9]{2}$'
ORDER BY c.relname ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Partition
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		pm, err := ParsePartitionName(name)
		if err != nil {
			continue
		}
		partEnd := pm.AddDate(0, 1, 0)
		if pm.Before(currentMonth) && !partEnd.After(cutoff) {
			out = append(out, Partition{Name: name, PeriodMonth: pm})
		}
	}
	return out, rows.Err()
}

func (b PGBackend) ReadPartition(ctx context.Context, partitionName string) ([]logs.Record, error) {
	if b.Pool == nil {
		return nil, ErrUnavailable
	}
	if _, err := ParsePartitionName(partitionName); err != nil {
		return nil, err
	}
	ident := pgx.Identifier{"public", partitionName}.Sanitize()
	rows, err := b.Pool.Query(ctx, `SELECT `+pgColumns+` FROM `+ident+` ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []logs.Record
	for rows.Next() {
		var r logs.Record
		if err := rows.Scan(&r.ID, &r.CreatedAt, &r.RequestID, &r.APIKeyID, &r.ModelRequested, &r.ModelResolved, &r.ProviderID, &r.ConnectionID, &r.ComboID, &r.StatusCode, &r.LatencyMs, &r.TTFTMs, &r.TokensIn, &r.TokensOut, &r.TokensCached, &r.CacheStatus, &r.CompressionOutcome, &r.CompressionBytesSaved, &r.ErrorCode, &r.RequestBody, &r.ResponseBody); err != nil {
			return nil, err
		}
		r.CompressionOutcome = strings.ToUpper(r.CompressionOutcome)
		r.Source = "archive"
		out = append(out, r)
	}
	return out, rows.Err()
}

func (b PGBackend) UpsertManifest(ctx context.Context, m Manifest) error {
	if b.Pool == nil {
		return ErrUnavailable
	}
	_, err := b.Pool.Exec(ctx, `INSERT INTO archive_manifests (
    partition_name, period_month, object_key, sha256, record_count, bytes, status
) VALUES ($1, $2::date, $3, $4, $5, $6, $7)
ON CONFLICT (partition_name) DO UPDATE SET
    period_month = EXCLUDED.period_month,
    object_key   = EXCLUDED.object_key,
    sha256       = EXCLUDED.sha256,
    record_count = EXCLUDED.record_count,
    bytes        = EXCLUDED.bytes,
    status       = EXCLUDED.status,
    updated_at   = now()`,
		m.PartitionName, m.PeriodMonth.UTC().Format(time.DateOnly), m.ObjectKey, m.SHA256, m.RecordCount, m.Bytes, m.Status)
	return err
}

func (b PGBackend) UpdateManifestStatus(ctx context.Context, partitionName, status string) error {
	if b.Pool == nil {
		return ErrUnavailable
	}
	_, err := b.Pool.Exec(ctx, `UPDATE archive_manifests SET status = $2, updated_at = now() WHERE partition_name = $1`, partitionName, status)
	return err
}

func (b PGBackend) DropPartition(ctx context.Context, partitionName string) error {
	if b.Pool == nil {
		return ErrUnavailable
	}
	if _, err := ParsePartitionName(partitionName); err != nil {
		return err
	}
	ident := pgx.Identifier{"public", partitionName}.Sanitize()
	_, err := b.Pool.Exec(ctx, `DROP TABLE `+ident)
	return err
}
