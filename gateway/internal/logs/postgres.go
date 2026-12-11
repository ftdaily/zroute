package logs

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/zstd"
	"zroute/gateway/internal/analytics"
)

// ArchiveReader fetches verified .ndjson.zst log objects from Garage S3.
type ArchiveReader interface {
	GetObject(ctx context.Context, key string) ([]byte, error)
}

type PGStore struct {
	Pool    *pgxpool.Pool
	Archive ArchiveReader
}

const columns = `id::text,created_at,COALESCE(request_id,''),COALESCE(api_key_id::text,''),COALESCE(model_requested,''),COALESCE(model_resolved,''),COALESCE(provider_id,''),COALESCE(connection_id::text,''),COALESCE(combo_id::text,''),status_code,latency_ms,ttft_ms,tokens_in,tokens_out,tokens_cached,COALESCE(cache_status,''),COALESCE(compression_outcome,''),compression_bytes_saved,COALESCE(error_code,''),request_body,response_body`
const insertSQL = `INSERT INTO call_logs(id,created_at,request_id,api_key_id,model_requested,model_resolved,provider_id,connection_id,combo_id,status_code,latency_ms,ttft_ms,tokens_in,tokens_out,tokens_cached,cache_status,compression_outcome,compression_bytes_saved,error_code,request_body,response_body)
 VALUES($1::uuid,$2,$3,$4::uuid,$5,$6,$7,$8::uuid,$9::uuid,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20::jsonb,$21::jsonb)
 ON CONFLICT(id,created_at) DO NOTHING`

func (s PGStore) WriteBatch(ctx context.Context, records []Record) error {
	if len(records) == 0 {
		return nil
	}
	if s.Pool == nil {
		return errors.New("log store unavailable")
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(context.Background())
	for _, r := range records {
		if e = validate(r); e != nil {
			return e
		}
		r, e = Redact(r)
		if e != nil {
			return e
		}
		result, err := tx.Exec(ctx, insertSQL, r.ID, r.CreatedAt, r.RequestID, optional(r.APIKeyID), optional(r.ModelRequested), optional(r.ModelResolved), optional(r.ProviderID), optional(r.ConnectionID), optional(r.ComboID), r.StatusCode, r.LatencyMs, r.TTFTMs, r.TokensIn, r.TokensOut, r.TokensCached, optional(r.CacheStatus), optional(strings.ToLower(r.CompressionOutcome)), r.CompressionBytesSaved, optional(r.ErrorCode), body(r.RequestBody), body(r.ResponseBody))
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			continue
		}
		// Missing routing dimensions are loggable (e.g. pre-dispatch failure), not invented.
		if r.APIKeyID != "" && r.ProviderID != "" && r.ModelResolved != "" {
			a := analytics.Aggregate{Day: r.CreatedAt.UTC().Format(time.DateOnly), APIKeyID: r.APIKeyID, ProviderID: r.ProviderID, Model: r.ModelResolved, ComboID: r.ComboID, Requests: 1, TokensIn: value(r.TokensIn), TokensOut: value(r.TokensOut), TokensCached: value(r.TokensCached), CostMicros: r.CostMicros}
			if e = analytics.Upsert(ctx, tx, a); e != nil {
				return e
			}
		}
	}
	return tx.Commit(ctx)
}
func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func body(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
func value(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
func scan(row pgx.Row) (Record, error) {
	var r Record
	e := row.Scan(&r.ID, &r.CreatedAt, &r.RequestID, &r.APIKeyID, &r.ModelRequested, &r.ModelResolved, &r.ProviderID, &r.ConnectionID, &r.ComboID, &r.StatusCode, &r.LatencyMs, &r.TTFTMs, &r.TokensIn, &r.TokensOut, &r.TokensCached, &r.CacheStatus, &r.CompressionOutcome, &r.CompressionBytesSaved, &r.ErrorCode, &r.RequestBody, &r.ResponseBody)
	if e != nil {
		return r, e
	}
	r.CompressionOutcome = strings.ToUpper(r.CompressionOutcome)
	r.Source = "hot"
	return Redact(r)
}

type archiveManifest struct {
	ObjectKey string
	SHA256    string
}

func (s PGStore) manifestsInRange(ctx context.Context, from, to time.Time) ([]archiveManifest, error) {
	rows, err := s.Pool.Query(ctx, `SELECT object_key, sha256 FROM archive_manifests
 WHERE status IN ('verified','dropped')
 AND ($1::timestamptz IS NULL OR ((period_month+interval '1 month') AT TIME ZONE 'UTC')>$1)
 AND ($2::timestamptz IS NULL OR (period_month::timestamp AT TIME ZONE 'UTC')<$2)
 ORDER BY period_month DESC`, instant(from), instant(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []archiveManifest
	for rows.Next() {
		var m archiveManifest
		if err := rows.Scan(&m.ObjectKey, &m.SHA256); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func readArchiveRecords(ctx context.Context, reader ArchiveReader, manifests []archiveManifest, q Query) ([]Record, error) {
	if len(manifests) == 0 {
		return nil, nil
	}
	if reader == nil {
		return nil, ErrArchiveUnavailable
	}
	var out []Record
	for _, m := range manifests {
		compressed, err := reader.GetObject(ctx, m.ObjectKey)
		if err != nil {
			return nil, ErrArchiveUnavailable
		}
		if m.SHA256 != "" {
			sum := sha256.Sum256(compressed)
			if hex.EncodeToString(sum[:]) != m.SHA256 {
				return nil, ErrArchiveUnavailable
			}
		}
		dec, err := zstd.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return nil, ErrArchiveUnavailable
		}
		br := bufio.NewReader(dec)
		for {
			line, rerr := br.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				var r Record
				if uerr := json.Unmarshal(line, &r); uerr != nil {
					dec.Close()
					return nil, ErrArchiveUnavailable
				}
				r.CompressionOutcome = strings.ToUpper(r.CompressionOutcome)
				if matchesQuery(r, q) {
					red, redErr := Redact(r)
					if redErr != nil {
						dec.Close()
						return nil, redErr
					}
					red.Source = "archive"
					out = append(out, red)
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					break
				}
				dec.Close()
				return nil, ErrArchiveUnavailable
			}
		}
		dec.Close()
	}
	return out, nil
}

func matchesQuery(r Record, q Query) bool {
	at := r.CreatedAt.UTC()
	if !q.From.IsZero() && at.Before(q.From.UTC()) {
		return false
	}
	if !q.To.IsZero() && !at.Before(q.To.UTC()) {
		return false
	}
	if q.APIKeyID != "" && r.APIKeyID != q.APIKeyID {
		return false
	}
	if q.RequestID != "" && r.RequestID != q.RequestID {
		return false
	}
	if !q.AfterTime.IsZero() {
		after := q.AfterTime.UTC()
		if at.After(after) || (at.Equal(after) && r.ID >= q.AfterID) {
			return false
		}
	}
	return true
}

func sortAndLimitRecords(records []Record, limit int) []Record {
	sort.Slice(records, func(i, j int) bool {
		if !records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].CreatedAt.After(records[j].CreatedAt)
		}
		return records[i].ID > records[j].ID
	})
	if limit > 0 && len(records) > limit+1 {
		return records[:limit+1]
	}
	return records
}
func instant(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
func (s PGStore) List(ctx context.Context, q Query) ([]Record, error) {
	if s.Pool == nil {
		return nil, errors.New("log store unavailable")
	}
	var archived []Record
	if q.Source != "hot" {
		manifests, e := s.manifestsInRange(ctx, q.From, q.To)
		if e != nil {
			return nil, e
		}
		if len(manifests) > 0 {
			archived, e = readArchiveRecords(ctx, s.Archive, manifests, q)
			if e != nil {
				return nil, e
			}
		} else if q.Source == "archive" && s.Archive == nil {
			return nil, ErrArchiveUnavailable
		}
		if q.Source == "archive" {
			if archived == nil {
				return []Record{}, nil
			}
			return sortAndLimitRecords(archived, q.Limit), nil
		}
	}
	rows, e := s.Pool.Query(ctx, `SELECT `+columns+` FROM call_logs
 WHERE ($1::timestamptz IS NULL OR created_at>=$1) AND ($2::timestamptz IS NULL OR created_at<$2)
 AND ($3::uuid IS NULL OR api_key_id=$3) AND ($4::text='' OR request_id=$4)
 AND ($5::timestamptz IS NULL OR (created_at,id)<($5::timestamptz,$6::uuid))
 ORDER BY created_at DESC,id DESC LIMIT $7`, instant(q.From), instant(q.To), optional(q.APIKeyID), q.RequestID, instant(q.AfterTime), optional(q.AfterID), q.Limit+1)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Record{}
	seen := make(map[string]struct{})
	for rows.Next() {
		r, e := scan(rows)
		if e != nil {
			return nil, e
		}
		seen[r.ID+"|"+r.CreatedAt.UTC().Format(time.RFC3339Nano)] = struct{}{}
		out = append(out, r)
	}
	if e := rows.Err(); e != nil {
		return nil, e
	}
	if len(archived) > 0 {
		for _, r := range archived {
			key := r.ID + "|" + r.CreatedAt.UTC().Format(time.RFC3339Nano)
			if _, exists := seen[key]; !exists {
				seen[key] = struct{}{}
				out = append(out, r)
			}
		}
		return sortAndLimitRecords(out, q.Limit), nil
	}
	return out, nil
}
func (s PGStore) Get(ctx context.Context, id string, at time.Time) (Record, error) {
	if s.Pool == nil {
		return Record{}, errors.New("log store unavailable")
	}
	r, e := scan(s.Pool.QueryRow(ctx, `SELECT `+columns+` FROM call_logs WHERE id=$1::uuid AND created_at=$2`, id, at))
	if !errors.Is(e, pgx.ErrNoRows) {
		return r, e
	}
	manifests, e := s.manifestsInRange(ctx, at, at.Add(time.Microsecond))
	if e != nil {
		return Record{}, e
	}
	if len(manifests) == 0 {
		return Record{}, ErrNotFound
	}
	recs, e := readArchiveRecords(ctx, s.Archive, manifests, Query{From: at, To: at.Add(time.Microsecond)})
	if e != nil {
		return Record{}, e
	}
	for _, rec := range recs {
		if rec.ID == id && rec.CreatedAt.UTC().Equal(at.UTC()) {
			return rec, nil
		}
	}
	return Record{}, ErrNotFound
}
