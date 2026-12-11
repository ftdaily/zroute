package cache

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
)

type memory struct{ items map[string][]byte }

func (m *memory) Get(_ context.Context, k string) ([]byte, error) {
	v, ok := m.items[k]
	if !ok {
		return nil, errors.New("miss")
	}
	return v, nil
}
func (m *memory) Set(_ context.Context, k string, v []byte, _ time.Duration) error {
	m.items[k] = append([]byte(nil), v...)
	return nil
}
func (m *memory) Delete(_ context.Context, k string) error { delete(m.items, k); return nil }

type dp struct{ searches, upserts int }

func (*dp) CanonicalHash(_ context.Context, r *pb.CanonicalHashRequest) (*pb.CanonicalHashResponse, error) {
	return &pb.CanonicalHashResponse{Hash: hash(string(r.Body) + r.Namespace + r.Provider + r.Model)}, nil
}
func (*dp) PrepareEmbeddingInput(_ context.Context, r *pb.PrepareEmbeddingInputRequest) (*pb.PrepareEmbeddingInputResponse, error) {
	return &pb.PrepareEmbeddingInputResponse{ClippedText: r.Texts[0]}, nil
}
func (d *dp) SemanticSearch(context.Context, *pb.SemanticSearchRequest) (*pb.SemanticSearchResponse, error) {
	d.searches++
	return &pb.SemanticSearchResponse{Matches: []*pb.SemanticMatch{{EntryId: "entry", Score: 1}}}, nil
}
func (d *dp) SemanticUpsert(context.Context, *pb.SemanticUpsertRequest) (*pb.SemanticUpsertResponse, error) {
	d.upserts++
	return &pb.SemanticUpsertResponse{}, nil
}
func (*dp) SemanticInvalidate(context.Context, *pb.SemanticInvalidateRequest) (*pb.SemanticInvalidateResponse, error) {
	return &pb.SemanticInvalidateResponse{}, nil
}

type embed struct{}

func (embed) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil }
func TestExactIsolationAndSemanticDefaultGate(t *testing.T) {
	d := &dp{}
	m := &memory{items: map[string][]byte{}}
	c := Cache{Dataplane: d, Store: m, Embeddings: embed{}, TTL: time.Minute}
	r := Request{Tenant: "tenant", Provider: "p", Model: "m", Body: []byte(`{"messages":[{"role":"user","content":"hello"}]}`), Kind: pb.RequestKind_REQUEST_KIND_PLAIN_CHAT}
	if err := c.Put(context.Background(), r, []byte(`{"reply":"cached"}`)); err != nil {
		t.Fatal(err)
	}
	v, ok := c.Get(context.Background(), r)
	if !ok || !json.Valid(v) {
		t.Fatal("exact miss")
	}
	r.Tenant = "other"
	if _, ok = c.Get(context.Background(), r); ok {
		t.Fatal("cross-tenant hit")
	}
	r.Tenant = "tenant"
	r.Body = []byte(`{"messages":[{"role":"user","content":"different"}]}`)
	r.Kind = pb.RequestKind_REQUEST_KIND_TOOL_CALLING
	if _, ok = c.Get(context.Background(), r); ok || d.searches != 1 {
		t.Fatal("tool semantic gate failed", d.searches)
	}
	_ = d
}
