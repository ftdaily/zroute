package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"
	"zroute/gateway/internal/httpx"
)

var ErrNotFound = errors.New("key not found")
var ErrConflict = errors.New("key revision conflict")

type Key struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Prefix        string     `json:"keyPrefix"`
	Hash          []byte     `json:"-"`
	StatusReason  *string    `json:"-"`
	Status        string     `json:"status"`
	AllowedModels []string   `json:"allowedModels"`
	Scopes        []string   `json:"scopes,omitempty"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	Revision      int64      `json:"revision"`
	CreatedAt     time.Time  `json:"createdAt"`
}

func (k Key) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", k.ID), slog.String("status", k.Status), slog.Int64("revision", k.Revision))
}

type Store interface {
	FindByHash(context.Context, []byte) (Key, error)
	Revision(context.Context, string) (int64, error)
}
type State interface {
	Get(context.Context, []byte) (Key, error)
	Put(context.Context, []byte, Key) error
	Invalidate(context.Context, []byte) error
}
type Service struct {
	Store Store
	State State
}
type principalKey struct{}

func Principal(ctx context.Context) (Key, bool) {
	k, ok := ctx.Value(principalKey{}).(Key)
	return k, ok
}
func Allowed(k Key, target string) bool {
	if len(k.AllowedModels) == 0 {
		return true
	}
	for _, v := range k.AllowedModels {
		if v == target {
			return true
		}
	}
	return false
}
func (s Service) Lookup(ctx context.Context, hash []byte) (Key, error) {
	if s.Store == nil {
		return Key{}, errors.New("authority unavailable")
	}
	if s.State != nil {
		cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		k, err := s.State.Get(cctx, hash)
		cancel()
		if err == nil {
			rev, e := s.Store.Revision(ctx, k.ID)
			if e != nil {
				return Key{}, e
			}
			if rev == k.Revision && rev > 0 {
				return k, nil
			}
		}
	}
	k, err := s.Store.FindByHash(ctx, hash)
	if err == nil && s.State != nil {
		cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		_ = s.State.Put(cctx, hash, k)
		cancel()
	}
	return k, err
}
func credentials(r *http.Request) (string, int) {
	vals := r.Header.Values("Authorization")
	if len(vals) > 1 || len(r.Header.Values("x-api-key")) > 1 {
		return "", 400
	}
	raw := r.Header.Get("Authorization")
	bearer := ""
	if raw != "" {
		parts := strings.Fields(raw)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return "", 401
		}
		bearer = parts[1]
	}
	key := r.Header.Get("x-api-key")
	anthropic := r.URL.Path == "/v1/messages" || r.URL.Path == "/v1/messages/count_tokens"
	if key != "" && bearer != "" && key != bearer {
		return "", 400
	}
	if bearer != "" {
		return bearer, 0
	}
	if anthropic && key != "" {
		return key, 0
	}
	return "", 401
}
func Admin(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			secret, status := credentials(r)
			a, b := sha256.Sum256([]byte(secret)), sha256.Sum256([]byte(token))
			if status != 0 || token == "" || subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
				httpx.Error(w, 401, "UNAUTHORIZED")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
func (s Service) authenticate(w http.ResponseWriter, r *http.Request) (Key, bool) {
	secret, status := credentials(r)
	if status != 0 {
		code := "UNAUTHORIZED"
		if status == 400 {
			code = "INVALID_ARGUMENT"
		}
		httpx.Error(w, status, code)
		return Key{}, false
	}
	hash := sha256.Sum256([]byte(secret))
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	k, err := s.Lookup(ctx, hash[:])
	if errors.Is(err, ErrNotFound) {
		httpx.Error(w, 401, "UNAUTHORIZED")
		return Key{}, false
	}
	if err != nil {
		httpx.Error(w, 503, "AUTH_STATE_UNAVAILABLE")
		return Key{}, false
	}
	if k.Status == "banned" {
		httpx.Error(w, 403, "KEY_BANNED")
		return Key{}, false
	}
	if k.Status != "active" || (k.ExpiresAt != nil && !k.ExpiresAt.After(time.Now())) {
		httpx.Error(w, 401, "UNAUTHORIZED")
		return Key{}, false
	}
	return k, true
}

// Authenticate validates the bearer credential and stores the principal in context
// without inspecting or requiring an inference JSON body.
func (s Service) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, k)))
	})
}

func (s Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		if r.Method == http.MethodPost {
			raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
			if e != nil {
				httpx.Error(w, 400, "INVALID_ARGUMENT")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var fields map[string]json.RawMessage
			var body struct {
				Model string
				Combo string
			}
			if httpx.ValidateJSON(raw) != nil || json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["model"], &body.Model) != nil || body.Model == "" {
				httpx.Error(w, 400, "INVALID_ARGUMENT")
				return
			}
			for name := range fields {
				if (strings.EqualFold(name, "model") && name != "model") || (strings.EqualFold(name, "combo") && name != "combo") {
					httpx.Error(w, 400, "INVALID_ARGUMENT")
					return
				}
			}
			if rawCombo, ok := fields["combo"]; ok {
				if string(rawCombo) == "null" || json.Unmarshal(rawCombo, &body.Combo) != nil || !httpx.Text(body.Combo, 1, 256) {
					httpx.Error(w, 400, "INVALID_ARGUMENT")
					return
				}
			}
			if !httpx.Text(body.Model, 1, 256) {
				httpx.Error(w, 400, "INVALID_ARGUMENT")
				return
			}
			if !Allowed(k, body.Model) || (body.Combo != "" && !Allowed(k, body.Combo)) {
				httpx.Error(w, 403, "KEY_POLICY_DENIED")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, k)))
	})
}

type ValkeyState struct{ Client valkey.Client }

func cacheKey(hash []byte) string { return "zroute:state:key:" + strings.ToLower(fmtHex(hash)) }
func fmtHex(b []byte) string {
	const hex = "0123456789abcdef"
	r := make([]byte, len(b)*2)
	for i, v := range b {
		r[i*2] = hex[v>>4]
		r[i*2+1] = hex[v&15]
	}
	return string(r)
}
func (s ValkeyState) Get(ctx context.Context, hash []byte) (Key, error) {
	if s.Client == nil {
		return Key{}, errors.New("state unavailable")
	}
	raw, err := s.Client.Do(ctx, s.Client.B().Get().Key(cacheKey(hash)).Build()).ToString()
	if err != nil {
		return Key{}, err
	}
	var k Key
	err = json.Unmarshal([]byte(raw), &k)
	return k, err
}
func (s ValkeyState) Put(ctx context.Context, hash []byte, k Key) error {
	if s.Client == nil {
		return errors.New("state unavailable")
	}
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return s.Client.Do(ctx, s.Client.B().Set().Key(cacheKey(hash)).Value(string(raw)).Ex(5*time.Second).Build()).Error()
}
func (s ValkeyState) Invalidate(ctx context.Context, hash []byte) error {
	if s.Client == nil {
		return errors.New("state unavailable")
	}
	if err := s.Client.Do(ctx, s.Client.B().Del().Key(cacheKey(hash)).Build()).Error(); err != nil {
		return err
	}
	return s.Client.Do(ctx, s.Client.B().Publish().Channel("zroute:state:key-invalidated").Message(fmtHex(hash)).Build()).Error()
}
