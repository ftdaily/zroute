package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/valkey-io/valkey-go"
	"math"
	"sync"
	"time"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/httpx"
)

type Store interface {
	Get(context.Context, string) ([]byte, error)
	Set(context.Context, string, []byte, time.Duration) error
	Delete(context.Context, string) error
}
type Dataplane interface {
	CanonicalHash(context.Context, *pb.CanonicalHashRequest) (*pb.CanonicalHashResponse, error)
	PrepareEmbeddingInput(context.Context, *pb.PrepareEmbeddingInputRequest) (*pb.PrepareEmbeddingInputResponse, error)
	SemanticSearch(context.Context, *pb.SemanticSearchRequest) (*pb.SemanticSearchResponse, error)
	SemanticUpsert(context.Context, *pb.SemanticUpsertRequest) (*pb.SemanticUpsertResponse, error)
	SemanticInvalidate(context.Context, *pb.SemanticInvalidateRequest) (*pb.SemanticInvalidateResponse, error)
}
type EmbeddingGenerator interface {
	Embed(context.Context, string) ([]float32, error)
}
type Request struct {
	Tenant, Provider, Model string
	Body                    []byte
	Kind                    pb.RequestKind
	HashParams              map[string]string
}
type Cache struct {
	Dataplane    Dataplane
	Store        Store
	Embeddings   EmbeddingGenerator
	TTL          time.Duration
	AllowNonChat bool
	mu           sync.Mutex
	blocked      map[string]bool
}
type entry struct {
	Body      []byte    `json:"body"`
	Expires   time.Time `json:"expires"`
	Namespace string    `json:"namespace"`
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func namespace(r Request) string {
	b, _ := json.Marshal([]string{r.Tenant, r.Provider, r.Model})
	return string(b)
}
func (c *Cache) key(ctx context.Context, r Request) (string, string, error) {
	if c == nil || c.Dataplane == nil || c.Store == nil || r.Tenant == "" || r.Provider == "" || r.Model == "" || httpx.ValidateJSON(r.Body) != nil {
		return "", "", errors.New("cache unavailable")
	}
	ns := namespace(r)
	c.mu.Lock()
	blocked := c.blocked[ns]
	c.mu.Unlock()
	if blocked {
		return "", "", errors.New("namespace invalidation pending")
	}
	h, err := c.Dataplane.CanonicalHash(ctx, &pb.CanonicalHashRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Body: r.Body, Provider: r.Provider, Model: r.Model, Namespace: ns, HashParams: r.HashParams})
	if err != nil || h == nil || len(h.Hash) != 64 {
		return "", "", errors.New("canonical hash unavailable")
	}
	if _, err = hex.DecodeString(h.Hash); err != nil {
		return "", "", err
	}
	return "zroute:cache:v1:" + hash(ns) + ":" + h.Hash, ns, nil
}
func (c *Cache) vector(ctx context.Context, r Request) ([]float32, error) {
	if c.Embeddings == nil || r.Kind == pb.RequestKind_REQUEST_KIND_UNSPECIFIED || r.Kind < pb.RequestKind_REQUEST_KIND_PLAIN_CHAT || r.Kind > pb.RequestKind_REQUEST_KIND_CODING_ASSISTANT || (r.Kind != pb.RequestKind_REQUEST_KIND_PLAIN_CHAT && !c.AllowNonChat) {
		return nil, errors.New("semantic policy")
	}
	p, err := c.Dataplane.PrepareEmbeddingInput(ctx, &pb.PrepareEmbeddingInputRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Texts: []string{string(r.Body)}})
	if err != nil || p == nil {
		return nil, errors.New("embedding preparation failed")
	}
	v, err := c.Embeddings.Embed(ctx, p.ClippedText)
	if err != nil || len(v) == 0 {
		return nil, errors.New("embedding failed")
	}
	norm := float64(0)
	for _, f := range v {
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return nil, errors.New("invalid embedding")
		}
		norm += float64(f) * float64(f)
	}
	if norm == 0 {
		return nil, errors.New("zero embedding")
	}
	return v, nil
}
func (c *Cache) read(ctx context.Context, key, ns string) ([]byte, bool) {
	raw, err := c.Store.Get(ctx, key)
	if err != nil {
		return nil, false
	}
	var e entry
	if json.Unmarshal(raw, &e) != nil || e.Namespace != ns || !e.Expires.After(time.Now()) || !json.Valid(e.Body) {
		return nil, false
	}
	return append([]byte(nil), e.Body...), true
}
func (c *Cache) Get(ctx context.Context, r Request) ([]byte, bool) {
	key, ns, err := c.key(ctx, r)
	if err != nil {
		return nil, false
	}
	if body, ok := c.read(ctx, key, ns); ok {
		return body, true
	}
	v, err := c.vector(ctx, r)
	if err != nil {
		return nil, false
	}
	matches, err := c.Dataplane.SemanticSearch(ctx, &pb.SemanticSearchRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Namespace: ns, Vector: v, Threshold: .95, TopK: 1, RequestKind: r.Kind, AllowNonChat: c.AllowNonChat})
	if err != nil || matches == nil {
		return nil, false
	}
	for _, m := range matches.Matches {
		if m == nil || m.Score < .95 || math.IsNaN(float64(m.Score)) || m.EntryId == "" {
			continue
		}
		if body, ok := c.read(ctx, "zroute:cache:semantic:"+hash(ns)+":"+m.EntryId, ns); ok {
			return body, true
		}
	}
	return nil, false
}
func (c *Cache) Put(ctx context.Context, r Request, body []byte) error {
	key, ns, err := c.key(ctx, r)
	if err != nil {
		return err
	}
	if !json.Valid(body) {
		return errors.New("invalid cached response")
	}
	ttl := c.TTL
	if ttl <= 0 {
		ttl = time.Minute
	}
	e := entry{Body: append([]byte(nil), body...), Namespace: ns, Expires: time.Now().Add(ttl)}
	raw, _ := json.Marshal(e)
	if err = c.Store.Set(ctx, key, raw, ttl); err != nil {
		return err
	}
	v, err := c.vector(ctx, r)
	if err != nil {
		return nil
	}
	id := hash(key)
	semanticKey := "zroute:cache:semantic:" + hash(ns) + ":" + id
	if err = c.Store.Set(ctx, semanticKey, raw, ttl); err != nil {
		return err
	}
	_, err = c.Dataplane.SemanticUpsert(ctx, &pb.SemanticUpsertRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Namespace: ns, EntryId: id, Vector: v, TtlSeconds: uint32(ttl / time.Second), RequestKind: r.Kind, AllowNonChat: c.AllowNonChat})
	if err != nil {
		_ = c.Store.Delete(ctx, semanticKey)
	}
	return err
}
func (c *Cache) Invalidate(ctx context.Context, r Request) error {
	if c == nil || c.Store == nil || c.Dataplane == nil || r.Tenant == "" || r.Provider == "" || r.Model == "" {
		return errors.New("cache unavailable")
	}
	ns := namespace(r)
	c.mu.Lock()
	if c.blocked == nil {
		c.blocked = map[string]bool{}
	}
	c.blocked[ns] = true
	c.mu.Unlock()
	_, err := c.Dataplane.SemanticInvalidate(ctx, &pb.SemanticInvalidateRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Namespace: ns})
	if err != nil {
		return err
	} // Old response entries expire; rotate scope locally until explicit flush support.
	return nil
}

type ValkeyStore struct{ Client valkey.Client }

func (v ValkeyStore) Get(ctx context.Context, k string) ([]byte, error) {
	if v.Client == nil {
		return nil, errors.New("cache unavailable")
	}
	s, err := v.Client.Do(ctx, v.Client.B().Get().Key(k).Build()).ToString()
	return []byte(s), err
}
func (v ValkeyStore) Set(ctx context.Context, k string, b []byte, ttl time.Duration) error {
	if v.Client == nil {
		return errors.New("cache unavailable")
	}
	return v.Client.Do(ctx, v.Client.B().Set().Key(k).Value(string(b)).Px(ttl).Build()).Error()
}
func (v ValkeyStore) Delete(ctx context.Context, k string) error {
	if v.Client == nil {
		return errors.New("cache unavailable")
	}
	return v.Client.Do(ctx, v.Client.B().Del().Key(k).Build()).Error()
}
