package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"zroute/gateway/internal/httpx"
)

type KeyStore interface {
	Get(context.Context, string) (Key, error)
	List(context.Context, int, string) ([]Key, error)
	Create(context.Context, Key) (Key, error)
	Update(context.Context, Key) (Key, error)
	Delete(context.Context, string) error
}
type Handler struct {
	Store KeyStore
	State State
}

func (h Handler) Routes(r chi.Router) {
	r.Get("/api/keys", h.list)
	r.Post("/api/keys", h.create)
	r.Get("/api/keys/{id}", h.get)
	r.Patch("/api/keys/{id}", h.patch)
	r.Delete("/api/keys/{id}", h.delete)
}
func (h Handler) failure(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrConflict) {
		httpx.Error(w, 409, "CONFLICT")
	} else if errors.Is(err, ErrNotFound) {
		httpx.Error(w, 404, "NOT_FOUND")
	} else {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
	}
}
func (h Handler) load(w http.ResponseWriter, r *http.Request) (Key, bool) {
	id := chi.URLParam(r, "id")
	if !httpx.UUID(id) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return Key{}, false
	}
	if h.Store == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return Key{}, false
	}
	k, err := h.Store.Get(r.Context(), id)
	if err != nil {
		h.failure(w, err)
		return Key{}, false
	}
	return k, true
}
func (h Handler) list(w http.ResponseWriter, r *http.Request) {
	n, after, err := httpx.Page(r)
	if err != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	items, err := h.Store.List(r.Context(), n+1, after)
	if err != nil {
		h.failure(w, err)
		return
	}
	var cursor *string
	if len(items) > n {
		items = items[:n]
		cursor = httpx.Cursor(items[n-1].ID)
	}
	if items == nil {
		items = []Key{}
	}
	httpx.JSON(w, 200, map[string]any{"items": items, "nextCursor": cursor})
}
func (h Handler) get(w http.ResponseWriter, r *http.Request) {
	if k, ok := h.load(w, r); ok {
		httpx.JSON(w, 200, k)
	}
}
func validKey(k Key) bool {
	if !httpx.Text(k.Name, 1, 100) {
		return false
	}
	seen := map[string]bool{}
	for _, m := range k.AllowedModels {
		if !httpx.Text(m, 1, 256) || seen[m] {
			return false
		}
		seen[m] = true
	}
	return k.Status == "active" || k.Status == "deactivated" || k.Status == "banned"
}
func (h Handler) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string     `json:"name"`
		Models  []string   `json:"allowedModels"`
		Scopes  []string   `json:"scopes"`
		Expires *time.Time `json:"expiresAt"`
	}
	if httpx.Decode(w, r, &in) != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	k := Key{ID: httpx.ID(), Name: in.Name, AllowedModels: in.Models, Scopes: in.Scopes, ExpiresAt: in.Expires, Status: "active", Revision: 1, CreatedAt: time.Now().UTC()}
	if k.AllowedModels == nil {
		k.AllowedModels = []string{}
	}
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	if !validKey(k) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		h.failure(w, err)
		return
	}
	secret := "zr_" + base64.RawURLEncoding.EncodeToString(b)
	digest := sha256.Sum256([]byte(secret))
	k.Hash = digest[:]
	k.Prefix = secret[:11]
	k, err := h.Store.Create(r.Context(), k)
	if err != nil {
		h.failure(w, err)
		return
	}
	httpx.JSON(w, 201, map[string]any{"key": k, "secret": secret})
}
func (h Handler) patch(w http.ResponseWriter, r *http.Request) {
	k, ok := h.load(w, r)
	if !ok {
		return
	}
	var fields map[string]json.RawMessage
	if httpx.Decode(w, r, &fields) != nil || len(fields) == 0 {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	for name, raw := range fields {
		var err error
		switch name {
		case "name":
			if string(raw) == "null" {
				err = errors.New("null")
			} else {
				err = json.Unmarshal(raw, &k.Name)
			}
		case "allowedModels":
			if string(raw) == "null" {
				err = errors.New("null")
			} else {
				err = json.Unmarshal(raw, &k.AllowedModels)
			}
		case "status":
			if string(raw) == "null" {
				err = errors.New("null")
			} else {
				err = json.Unmarshal(raw, &k.Status)
			}
		case "statusReason":
			var reason string
			err = json.Unmarshal(raw, &reason)
			if string(raw) == "null" || !httpx.Text(reason, 0, 1024) {
				err = errors.New("reason")
			}
			k.StatusReason = &reason
		case "expiresAt":
			err = json.Unmarshal(raw, &k.ExpiresAt)
		default:
			err = errors.New("unknown field")
		}
		if err != nil {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	if !validKey(k) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	k, err := h.Store.Update(r.Context(), k)
	if err != nil {
		h.failure(w, err)
		return
	}
	if !h.invalidate(w, r, k.Hash) {
		return
	}
	httpx.JSON(w, 200, k)
}
func (h Handler) invalidate(w http.ResponseWriter, r *http.Request, hash []byte) bool {
	if h.State != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 100*time.Millisecond)
		defer cancel()
		if err := h.State.Invalidate(ctx, hash); err != nil {
			httpx.Error(w, 503, "AUTH_STATE_UNAVAILABLE")
			return false
		}
	}
	return true
}
func (h Handler) delete(w http.ResponseWriter, r *http.Request) {
	k, ok := h.load(w, r)
	if !ok {
		return
	}
	if err := h.Store.Delete(r.Context(), k.ID); err != nil {
		h.failure(w, err)
		return
	}
	if h.invalidate(w, r, k.Hash) {
		w.WriteHeader(204)
	}
}

type PGStore struct{ Pool *pgxpool.Pool }

const keyColumns = "id::text,name,key_prefix,key_hash,status,allowed_models,scopes,expires_at,revision,created_at,status_reason"

func scanKey(row pgx.Row) (Key, error) {
	var k Key
	err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.Hash, &k.Status, &k.AllowedModels, &k.Scopes, &k.ExpiresAt, &k.Revision, &k.CreatedAt, &k.StatusReason)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return k, err
}
func (s PGStore) FindByHash(ctx context.Context, h []byte) (Key, error) {
	return scanKey(s.Pool.QueryRow(ctx, "SELECT "+keyColumns+" FROM api_keys WHERE key_hash=$1", h))
}
func (s PGStore) Revision(ctx context.Context, id string) (int64, error) {
	var rev int64
	err := s.Pool.QueryRow(ctx, "SELECT revision FROM api_keys WHERE id=$1", id).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return rev, err
}
func (s PGStore) Get(ctx context.Context, id string) (Key, error) {
	return scanKey(s.Pool.QueryRow(ctx, "SELECT "+keyColumns+" FROM api_keys WHERE id=$1", id))
}
func (s PGStore) List(ctx context.Context, n int, after string) ([]Key, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+keyColumns+" FROM api_keys WHERE ($1='' OR id::text>$1) ORDER BY id LIMIT $2", after, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Key{}
	for rows.Next() {
		k, e := scanKey(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
func (s PGStore) Create(ctx context.Context, k Key) (Key, error) {
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	return scanKey(s.Pool.QueryRow(ctx, "INSERT INTO api_keys(id,name,key_prefix,key_hash,allowed_models,scopes,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING "+keyColumns, k.ID, k.Name, k.Prefix, k.Hash, k.AllowedModels, k.Scopes, k.ExpiresAt))
}
func (s PGStore) Update(ctx context.Context, k Key) (Key, error) {
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	updated, err := scanKey(s.Pool.QueryRow(ctx, "UPDATE api_keys SET name=$2,status=$3,allowed_models=$4,scopes=$8,expires_at=$5,status_reason=$7 WHERE id=$1 AND revision=$6 RETURNING "+keyColumns, k.ID, k.Name, k.Status, k.AllowedModels, k.ExpiresAt, k.Revision, k.StatusReason, k.Scopes))
	if errors.Is(err, ErrNotFound) {
		if _, e := s.Get(ctx, k.ID); e == nil {
			return Key{}, ErrConflict
		}
	}
	return updated, err
}
func (s PGStore) Delete(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, "DELETE FROM api_keys WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
