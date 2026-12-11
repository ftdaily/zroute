// Package recovery persists originals before lossy compression. Memory backends
// are explicit test backing, not evidence that Garage is available.
package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"
)

var (
	ErrNotFound    = errors.New("recovery: not found")
	ErrUnavailable = errors.New("recovery: unavailable")
	ErrIntegrity   = errors.New("recovery: integrity failure")
	ErrCollision   = errors.New("recovery: ambiguous reference")
	ErrInvalid     = errors.New("recovery: invalid input")
)

const MaxTTL = 24 * time.Hour

type Metadata struct {
	Digest    string    `json:"digest"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ArtifactStore implementations retain bytes at least until expiresAt. Repeated
// Put calls must never shorten retention. Get returns caller-owned bytes.
type ArtifactStore interface {
	Ready(context.Context) bool
	Put(context.Context, string, []byte, time.Time) error
	Get(context.Context, string) ([]byte, error)
}

// StateStore Put atomically rejects a different digest at an existing key and
// never shortens an existing expiry. Infrastructure errors are not misses.
type StateStore interface {
	Ready(context.Context) bool
	Put(context.Context, string, Metadata) error
	Get(context.Context, string) (Metadata, error)
}

type Store struct {
	Artifacts ArtifactStore
	State     StateStore
	TTL       time.Duration
}

func (s *Store) Ready(ctx context.Context) bool {
	return s != nil && ctx.Err() == nil && s.Artifacts != nil && s.State != nil && s.Artifacts.Ready(ctx) && s.State.Ready(ctx)
}

func scopeKey(tenant, session string) string {
	h := sha256.New()
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(tenant)))
	h.Write(lenBuf[:])
	h.Write([]byte(tenant))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(session)))
	h.Write(lenBuf[:])
	h.Write([]byte(session))
	return hex.EncodeToString(h.Sum(nil))
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Store) Save(ctx context.Context, tenant, session string, original []byte) (string, error) {
	if !s.Ready(ctx) {
		return "", ErrUnavailable
	}
	if tenant == "" || session == "" || s.TTL <= 0 || s.TTL > MaxTTL {
		return "", ErrInvalid
	}
	original = append([]byte(nil), original...)
	digest := digestOf(original)
	ref := digest[:24]
	scope := scopeKey(tenant, session)
	expires := time.Now().Add(s.TTL)
	if err := s.Artifacts.Put(ctx, scope+":"+digest, original, expires); err != nil {
		return "", err
	}
	verified, err := s.Artifacts.Get(ctx, scope+":"+digest)
	if err != nil {
		return "", err
	}
	if digestOf(verified) != digest {
		return "", ErrIntegrity
	}
	if !time.Now().Before(expires) {
		return "", ErrUnavailable
	}
	if err := s.State.Put(ctx, scope+":"+ref, Metadata{Digest: digest, ExpiresAt: expires}); err != nil {
		return "", err
	}
	return ref, nil
}

func (s *Store) Retrieve(ctx context.Context, tenant, session, ref string) ([]byte, error) {
	if !s.Ready(ctx) {
		return nil, ErrUnavailable
	}
	if tenant == "" || session == "" || len(ref) != 24 {
		return nil, ErrNotFound
	}
	if _, err := hex.DecodeString(ref); err != nil {
		return nil, ErrNotFound
	}
	scope := scopeKey(tenant, session)
	m, err := s.State.Get(ctx, scope+":"+ref)
	if err != nil {
		return nil, err
	}
	if !time.Now().Before(m.ExpiresAt) {
		return nil, ErrNotFound
	}
	if len(m.Digest) != 64 {
		return nil, ErrIntegrity
	}
	if _, err := hex.DecodeString(m.Digest); err != nil || m.Digest[:24] != ref {
		return nil, ErrIntegrity
	}
	b, err := s.Artifacts.Get(ctx, scope+":"+m.Digest)
	if err != nil {
		return nil, err
	}
	if !time.Now().Before(m.ExpiresAt) {
		return nil, ErrNotFound
	}
	if digestOf(b) != m.Digest {
		return nil, ErrIntegrity
	}
	return b, nil
}
