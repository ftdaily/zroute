package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/dataplane"
	pb "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/recovery"
)

type metric struct {
	Engine    string  `json:"engine"`
	Before    *uint32 `json:"tokens_before"`
	After     *uint32 `json:"tokens_after"`
	Delta     *int64  `json:"token_delta"`
	Latency   float64 `json:"latency_ms"`
	Outcome   string  `json:"outcome"`
	Estimated bool    `json:"estimated"`
	Error     string  `json:"error,omitempty"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("zroute-bench", flag.ContinueOnError)
	socket := flags.String("socket", "", "Rust UDS path")
	fixture := flags.String("fixture", "", "request fixture JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *socket == "" || *fixture == "" {
		return fmt.Errorf("--socket and --fixture are required")
	}
	raw, err := os.ReadFile(*fixture)
	if err != nil {
		return fmt.Errorf("cannot read fixture")
	}
	if httpx.ValidateJSON(raw) != nil {
		return fmt.Errorf("invalid fixture JSON")
	}
	var envelope map[string]json.RawMessage
	_ = json.Unmarshal(raw, &envelope)
	if req := envelope["request"]; len(req) > 0 {
		raw = req
	}
	client, err := dataplane.New(*socket, 3, time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	ctx := context.Background()
	if _, err = client.Handshake(ctx, &pb.HandshakeRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}}); err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	dispatcher := compression.Dispatcher{
		Dataplane: client,
		Recovery: &recovery.Store{
			Artifacts: recovery.NewMemoryArtifacts(),
			State:     recovery.NewMemoryState(),
			TTL:       time.Minute,
		},
	}

	engines := []string{
		"off",
		"lite",
		"tool-schema",
		"session-dedup",
		"headroom",
		"rtk",
		"caveman@adaptive_safe",
		"caveman@balanced",
	}

	rows := make([]metric, 0, len(engines))
	for _, spec := range engines {
		engine, profile, hasAt := strings.Cut(spec, "@")
		if !hasAt {
			profile = ""
		}
		start := time.Now()
		result := dispatcher.Apply(ctx, compression.Request{
			Engine:  engine,
			Profile: profile,
			Body:    raw,
			Tenant:  "benchmark",
			Session: "benchmark",
		})
		row := metric{Engine: spec, Outcome: result.Outcome}
		before, e1 := client.CountTokens(ctx, &pb.CountTokensRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Texts: []string{string(raw)}})
		after, e2 := client.CountTokens(ctx, &pb.CountTokensRequest{Meta: &pb.RequestMeta{RequestId: httpx.ID()}, Texts: []string{string(result.Body)}})
		if e1 == nil && e2 == nil {
			b, a := before.TotalTokens, after.TotalTokens
			delta := int64(b) - int64(a)
			row.Before = &b
			row.After = &a
			row.Delta = &delta
			row.Estimated = before.Estimated || after.Estimated
		} else {
			row.Error = "token_count_unavailable"
		}
		row.Latency = float64(time.Since(start).Microseconds()) / 1000
		rows = append(rows, row)
	}
	return json.NewEncoder(out).Encode(rows)
}
