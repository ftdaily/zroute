package dataplane

import (
	"context"
	"google.golang.org/grpc/health/grpc_health_v1"
	"testing"
	"time"
)

func TestDisabledAndUnavailable(t *testing.T) {
	for _, path := range []string{"", "/nonexistent/zroute.sock"} {
		c, err := New(path, 2, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err = c.Call(context.Background(), "CountTokens", &grpc_health_v1.HealthCheckRequest{}, &grpc_health_v1.HealthCheckResponse{})
		if err == nil {
			t.Fatal("unavailable sidecar accepted")
		}
		if time.Since(start) > time.Second {
			t.Fatal("deadline not bounded")
		}
		c.Close()
	}
	if Deadline("Compress") != 250*time.Millisecond || Deadline("CanonicalHash") != 50*time.Millisecond || Deadline("Handshake") != 100*time.Millisecond {
		t.Fatal("wrong budgets")
	}
}
