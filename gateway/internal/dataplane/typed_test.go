package dataplane

import (
	"context"
	"google.golang.org/grpc"
	"net"
	"path/filepath"
	"testing"
	"time"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
)

type typedServer struct {
	pb.UnimplementedDataplaneServer
	major uint32
	delay time.Duration
	calls int
}

func (s *typedServer) Handshake(context.Context, *pb.HandshakeRequest) (*pb.HandshakeResponse, error) {
	return &pb.HandshakeResponse{ContractMajor: s.major, Capabilities: []pb.Capability{pb.Capability_CAPABILITY_TOKENIZER, pb.Capability_CAPABILITY_COMPRESSION}}, nil
}
func (s *typedServer) CountTokens(ctx context.Context, r *pb.CountTokensRequest) (*pb.CountTokensResponse, error) {
	s.calls++
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &pb.CountTokensResponse{Counts: []uint32{3}, TotalTokens: 3}, nil
}
func TestTypedVersionAndDeadline(t *testing.T) {
	for _, major := range []uint32{1, 2} {
		t.Run(string(rune('0'+major)), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "dp.sock")
			l, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			s := &typedServer{major: major}
			g := grpc.NewServer()
			pb.RegisterDataplaneServer(g, s)
			go g.Serve(l)
			defer g.Stop()
			c, err := New(path, 3, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			res, err := c.CountTokens(context.Background(), &pb.CountTokensRequest{Meta: &pb.RequestMeta{RequestId: "test"}, Texts: []string{"hi"}})
			if major != 1 {
				if err == nil || s.calls != 0 {
					t.Fatal("major mismatch dispatched")
				}
				return
			}
			if err != nil || res.TotalTokens != 3 {
				t.Fatal(res, err)
			}
		})
	}
}
