package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
)

func TestHealthcheckFlag(t *testing.T) {
	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(statusCode)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	getenv := func(k string) string {
		if k == "ZROUTE_LISTEN_ADDR" {
			return addr
		}
		return ""
	}

	var out bytes.Buffer
	if err := runArgs([]string{"--healthcheck"}, getenv, &out); err != nil {
		t.Fatalf("expected --healthcheck 200 to succeed, got %v", err)
	}

	statusCode = http.StatusServiceUnavailable
	if err := runArgs([]string{"--healthcheck"}, getenv, &out); err == nil {
		t.Fatal("expected --healthcheck 503 to fail")
	}

	if got := normalizeHealthAddr("0.0.0.0:20130"); got != "127.0.0.1:20130" {
		t.Fatalf("normalizeHealthAddr(0.0.0.0:20130) = %q", got)
	}
	if got := normalizeHealthAddr(":20130"); got != "127.0.0.1:20130" {
		t.Fatalf("normalizeHealthAddr(:20130) = %q", got)
	}
}

func TestMigrateFlagMissingDSN(t *testing.T) {
	var out bytes.Buffer
	err := runArgs([]string{"--migrate"}, func(string) string { return "" }, &out)
	if err == nil || !strings.Contains(err.Error(), "ZROUTE_POSTGRES_DSN") {
		t.Fatalf("expected missing DSN error, got %v", err)
	}
}

type testDPServer struct{ pb.UnimplementedDataplaneServer }

func (testDPServer) Handshake(context.Context, *pb.HandshakeRequest) (*pb.HandshakeResponse, error) {
	return &pb.HandshakeResponse{ContractMajor: 1}, nil
}

func TestDataplaneCheckFlag(t *testing.T) {
	var out bytes.Buffer
	if err := runArgs([]string{"--dataplane-check"}, func(string) string { return "" }, &out); err == nil {
		t.Fatal("expected error when ZROUTE_DATAPLANE_SOCKET is empty")
	}

	sock := filepath.Join(t.TempDir(), "dp.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gs := grpc.NewServer()
	pb.RegisterDataplaneServer(gs, testDPServer{})
	go gs.Serve(ln)
	defer gs.Stop()

	getenv := func(k string) string {
		if k == "ZROUTE_DATAPLANE_SOCKET" {
			return sock
		}
		return ""
	}
	if err := runArgs([]string{"--dataplane-check"}, getenv, &out); err != nil {
		t.Fatalf("expected --dataplane-check to succeed, got %v", err)
	}
}
