package dataplane

import (
	"context"
	"errors"
	"google.golang.org/protobuf/proto"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
)

var ErrVersion = errors.New("dataplane contract major mismatch")

func (c *Client) Handshake(ctx context.Context, r *pb.HandshakeRequest) (*pb.HandshakeResponse, error) {
	if r == nil || r.Meta == nil || r.Meta.RequestId == "" {
		return nil, ErrDisabled
	}
	out := &pb.HandshakeResponse{}
	if err := c.Call(ctx, "Handshake", r, out); err != nil {
		return nil, err
	}
	if out.ContractMajor != 1 {
		return nil, ErrVersion
	}
	return out, nil
}
func (c *Client) typed(ctx context.Context, method string, meta *pb.RequestMeta, capability pb.Capability, in, out proto.Message) error {
	if meta == nil || meta.RequestId == "" {
		return ErrDisabled
	}
	h, err := c.Handshake(ctx, &pb.HandshakeRequest{Meta: meta})
	if err != nil {
		return err
	}
	for _, cap := range h.Capabilities {
		if cap == capability {
			return c.Call(ctx, method, in, out)
		}
	}
	return ErrDisabled
}
func (c *Client) CanonicalHash(ctx context.Context, r *pb.CanonicalHashRequest) (*pb.CanonicalHashResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.CanonicalHashResponse{}
	err := c.typed(ctx, "CanonicalHash", r.Meta, pb.Capability_CAPABILITY_EXACT_HASH, r, out)
	return out, err
}
func (c *Client) PrepareEmbeddingInput(ctx context.Context, r *pb.PrepareEmbeddingInputRequest) (*pb.PrepareEmbeddingInputResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.PrepareEmbeddingInputResponse{}
	err := c.typed(ctx, "PrepareEmbeddingInput", r.Meta, pb.Capability_CAPABILITY_SEMANTIC_INDEX, r, out)
	return out, err
}
func (c *Client) SemanticSearch(ctx context.Context, r *pb.SemanticSearchRequest) (*pb.SemanticSearchResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.SemanticSearchResponse{}
	err := c.typed(ctx, "SemanticSearch", r.Meta, pb.Capability_CAPABILITY_SEMANTIC_INDEX, r, out)
	return out, err
}
func (c *Client) SemanticUpsert(ctx context.Context, r *pb.SemanticUpsertRequest) (*pb.SemanticUpsertResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.SemanticUpsertResponse{}
	err := c.typed(ctx, "SemanticUpsert", r.Meta, pb.Capability_CAPABILITY_SEMANTIC_INDEX, r, out)
	return out, err
}
func (c *Client) SemanticInvalidate(ctx context.Context, r *pb.SemanticInvalidateRequest) (*pb.SemanticInvalidateResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.SemanticInvalidateResponse{}
	err := c.typed(ctx, "SemanticInvalidate", r.Meta, pb.Capability_CAPABILITY_SEMANTIC_INDEX, r, out)
	return out, err
}
func (c *Client) CountTokens(ctx context.Context, r *pb.CountTokensRequest) (*pb.CountTokensResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.CountTokensResponse{}
	err := c.typed(ctx, "CountTokens", r.Meta, pb.Capability_CAPABILITY_TOKENIZER, r, out)
	return out, err
}
func (c *Client) Compress(ctx context.Context, r *pb.CompressRequest) (*pb.CompressResponse, error) {
	if r == nil {
		return nil, ErrDisabled
	}
	out := &pb.CompressResponse{}
	err := c.typed(ctx, "Compress", r.Meta, pb.Capability_CAPABILITY_COMPRESSION, r, out)
	return out, err
}
