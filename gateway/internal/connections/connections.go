package connections

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"net/http"
	"time"
	"zroute/gateway/internal/httpx"
)

var ErrNotFound = errors.New("connection not found")
var ErrConflict = errors.New("connection update conflict")

type Cipher struct{ aead cipher.AEAD }

func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != 32 {
		return nil, errors.New("AES-256 key required")
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(b)
	return &Cipher{a}, err
}
func (c *Cipher) Encrypt(plain []byte, id string) ([]byte, error) {
	if c == nil {
		return nil, errors.New("encryption disabled")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plain, []byte("zroute:credentials:v1:"+id)), nil
}
func (c *Cipher) Decrypt(data []byte, id string) ([]byte, error) {
	if c == nil || len(data) < c.aead.NonceSize()+c.aead.Overhead() {
		return nil, errors.New("invalid encrypted credentials")
	}
	n := c.aead.NonceSize()
	return c.aead.Open(nil, data[:n], data[n:], []byte("zroute:credentials:v1:"+id))
}

type Connection struct {
	ID           string     `json:"id"`
	ProviderID   string     `json:"providerId"`
	Name         string     `json:"name"`
	AuthType     string     `json:"authType"`
	Status       string     `json:"status"`
	Priority     int32      `json:"priority"`
	ExpiresAt    *time.Time `json:"oauthExpiresAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	Encrypted    []byte     `json:"-"`
	BaseURL      string     `json:"-"`
	TargetFormat string     `json:"-"`
}

func (c Connection) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", c.ID), slog.String("status", c.Status))
}

type Store interface {
	Get(context.Context, string) (Connection, error)
	List(context.Context, int, string) ([]Connection, error)
	Save(context.Context, Connection, bool) (Connection, error)
	Delete(context.Context, string) error
}
type Handler struct {
	Store  Store
	Cipher *Cipher
}

func (h Handler) Routes(r chi.Router) {
	r.Get("/api/providers", h.list)
	r.Post("/api/providers", h.create)
	r.Get("/api/providers/{id}", h.get)
	r.Patch("/api/providers/{id}", h.patch)
	r.Delete("/api/providers/{id}", h.delete)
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
func (h Handler) load(w http.ResponseWriter, r *http.Request) (Connection, bool) {
	id := chi.URLParam(r, "id")
	if !httpx.UUID(id) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return Connection{}, false
	}
	if h.Store == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return Connection{}, false
	}
	c, err := h.Store.Get(r.Context(), id)
	if err != nil {
		h.failure(w, err)
		return c, false
	}
	return c, true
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
		items = []Connection{}
	}
	httpx.JSON(w, 200, map[string]any{"items": items, "nextCursor": cursor})
}
func (h Handler) get(w http.ResponseWriter, r *http.Request) {
	if c, ok := h.load(w, r); ok {
		httpx.JSON(w, 200, c)
	}
}

type Credentials struct {
	APIKey       string `json:"apiKey,omitempty"`
	AccessToken  string `json:"accessToken,omitempty"`
	RefreshToken string `json:"refreshToken,omitempty"`
}

func (c Credentials) LogValue() slog.Value { return slog.StringValue("[REDACTED]") }
func (c Credentials) valid(kind string) bool {
	if kind == "api_key" && c.APIKey == "" || kind == "oauth" && c.AccessToken == "" {
		return false
	}
	for _, s := range []string{c.APIKey, c.AccessToken, c.RefreshToken} {
		if !httpx.Text(s, 0, 16384) {
			return false
		}
	}
	return true
}
func valid(c Connection) bool {
	return httpx.Text(c.Name, 1, 100) && httpx.Text(c.ProviderID, 1, 256) && (c.AuthType == "api_key" || c.AuthType == "oauth") && (c.Status == "active" || c.Status == "deactivated" || c.Status == "banned")
}
func (h Handler) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProviderID  string      `json:"providerId"`
		Name        string      `json:"name"`
		AuthType    string      `json:"authType"`
		Credentials Credentials `json:"credentials"`
		ExpiresAt   *time.Time  `json:"oauthExpiresAt"`
		Priority    int32       `json:"priority"`
	}
	if httpx.Decode(w, r, &in) != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	now := time.Now().UTC()
	c := Connection{ID: httpx.ID(), ProviderID: in.ProviderID, Name: in.Name, AuthType: in.AuthType, Status: "active", Priority: in.Priority, ExpiresAt: in.ExpiresAt, CreatedAt: now, UpdatedAt: now}
	if !valid(c) || !in.Credentials.valid(c.AuthType) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil || h.Cipher == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	raw, _ := json.Marshal(in.Credentials)
	var err error
	c.Encrypted, err = h.Cipher.Encrypt(raw, c.ID)
	if err == nil {
		c, err = h.Store.Save(r.Context(), c, true)
	}
	if err != nil {
		h.failure(w, err)
		return
	}
	httpx.JSON(w, 201, c)
}
func (h Handler) patch(w http.ResponseWriter, r *http.Request) {
	c, ok := h.load(w, r)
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
		if string(raw) == "null" && name != "oauthExpiresAt" {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
		switch name {
		case "name":
			err = json.Unmarshal(raw, &c.Name)
		case "status":
			err = json.Unmarshal(raw, &c.Status)
		case "priority":
			err = json.Unmarshal(raw, &c.Priority)
		case "oauthExpiresAt":
			err = json.Unmarshal(raw, &c.ExpiresAt)
		case "credentials":
			var creds Credentials
			// Decode nested credentials with the same unknown-field validation as creates.
			err = decodeCredentials(raw, &creds)
			if err == nil && !creds.valid(c.AuthType) {
				err = errors.New("invalid credentials")
			}
			if err == nil {
				if h.Cipher == nil {
					httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
					return
				}
				p, _ := json.Marshal(creds)
				c.Encrypted, err = h.Cipher.Encrypt(p, c.ID)
			}
		default:
			err = errors.New("unknown field")
		}
		if err != nil {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	if !valid(c) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	c, err := h.Store.Save(r.Context(), c, false)
	if err != nil {
		h.failure(w, err)
		return
	}
	httpx.JSON(w, 200, c)
}
func (h Handler) delete(w http.ResponseWriter, r *http.Request) {
	c, ok := h.load(w, r)
	if !ok {
		return
	}
	if err := h.Store.Delete(r.Context(), c.ID); err != nil {
		h.failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func decodeCredentials(raw []byte, c *Credentials) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if len(fields) == 0 {
		return errors.New("empty credentials")
	}
	for k, v := range fields {
		if k != "apiKey" && k != "accessToken" && k != "refreshToken" {
			return errors.New("unknown credential")
		}
		var s string
		if string(v) == "null" || json.Unmarshal(v, &s) != nil || !httpx.Text(s, 1, 16384) {
			return errors.New("invalid credential")
		}
	}
	return json.Unmarshal(raw, (*credentialValue)(c))
}

type credentialValue Credentials

func (c *Credentials) UnmarshalJSON(raw []byte) error { return decodeCredentials(raw, c) }

type PGStore struct{ Pool *pgxpool.Pool }

const columns = "id::text,provider_id,name,auth_type,status,priority,oauth_expires_at,created_at,updated_at,credentials_enc,COALESCE(base_url_override,''),COALESCE(metadata->>'targetFormat','')"

func scan(row pgx.Row) (Connection, error) {
	var c Connection
	err := row.Scan(&c.ID, &c.ProviderID, &c.Name, &c.AuthType, &c.Status, &c.Priority, &c.ExpiresAt, &c.CreatedAt, &c.UpdatedAt, &c.Encrypted, &c.BaseURL, &c.TargetFormat)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return c, err
}
func (s PGStore) Get(ctx context.Context, id string) (Connection, error) {
	return scan(s.Pool.QueryRow(ctx, "SELECT "+columns+" FROM provider_connections WHERE id=$1", id))
}
func (s PGStore) List(ctx context.Context, n int, after string) ([]Connection, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+columns+" FROM provider_connections WHERE ($1='' OR id::text>$1) ORDER BY id LIMIT $2", after, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, e := scan(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (s PGStore) Save(ctx context.Context, c Connection, create bool) (Connection, error) {
	if create {
		return scan(s.Pool.QueryRow(ctx, "INSERT INTO provider_connections(id,provider_id,name,auth_type,status,priority,oauth_expires_at,credentials_enc) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING "+columns, c.ID, c.ProviderID, c.Name, c.AuthType, c.Status, c.Priority, c.ExpiresAt, c.Encrypted))
	}
	updated, err := scan(s.Pool.QueryRow(ctx, "UPDATE provider_connections SET name=$2,status=$3,priority=$4,oauth_expires_at=$5,credentials_enc=$6,updated_at=clock_timestamp() WHERE id=$1 AND updated_at=$7 RETURNING "+columns, c.ID, c.Name, c.Status, c.Priority, c.ExpiresAt, c.Encrypted, c.UpdatedAt))
	if errors.Is(err, ErrNotFound) {
		if _, e := s.Get(ctx, c.ID); e == nil {
			return Connection{}, ErrConflict
		}
	}
	return updated, err
}
func (s PGStore) Delete(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, "DELETE FROM provider_connections WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
