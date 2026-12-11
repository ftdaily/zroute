package dataplane

import (
	"context"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestUDSDeadlineAndCircuit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dp.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		<-stream.Context().Done()
		return status.Error(codes.DeadlineExceeded, "expired")
	}))
	go server.Serve(listener)
	defer server.Stop()
	c, err := New(path, 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := time.Now()
	if err = c.Call(context.Background(), "CanonicalHash", &grpc_health_v1.HealthCheckRequest{}, &grpc_health_v1.HealthCheckResponse{}); err == nil {
		t.Fatal("deadline missing")
	}
	if time.Since(start) > time.Second {
		t.Fatal("unbounded RPC")
	}
	if err = c.Call(context.Background(), "CanonicalHash", &grpc_health_v1.HealthCheckRequest{}, &grpc_health_v1.HealthCheckResponse{}); err != ErrDisabled {
		t.Fatal("circuit failed", err)
	}
}
