package dataplane

import (
	"context"
	"errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
	"net"
	"sync"
	"time"
)

var ErrDisabled = errors.New("dataplane disabled or circuit open")

type Client struct {
	conn                *grpc.ClientConn
	mu                  sync.Mutex
	failures, threshold int
	openUntil           time.Time
	cooldown            time.Duration
	probe               bool
}

func New(socket string, threshold int, cooldown time.Duration) (*Client, error) {
	if threshold < 1 {
		threshold = 3
	}
	if cooldown <= 0 {
		cooldown = time.Second
	}
	c := &Client{threshold: threshold, cooldown: cooldown}
	if socket == "" {
		return c, nil
	}
	conn, err := grpc.NewClient("passthrough:///dataplane", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}))
	c.conn = conn
	return c, err
}
func Deadline(method string) time.Duration {
	switch method {
	case "CanonicalHash", "CountTokens":
		return 50 * time.Millisecond
	case "Compress":
		return 250 * time.Millisecond
	default:
		return 100 * time.Millisecond
	}
}
func (c *Client) Call(ctx context.Context, method string, in, out proto.Message) error {
	if c == nil || c.conn == nil {
		return ErrDisabled
	}
	switch method {
	case "Handshake", "CanonicalHash", "CountTokens", "Compress", "PrepareEmbeddingInput", "SemanticSearch", "SemanticUpsert", "SemanticInvalidate":
	default:
		return ErrDisabled
	}
	c.mu.Lock()
	if !c.openUntil.IsZero() {
		if time.Now().Before(c.openUntil) || c.probe {
			c.mu.Unlock()
			return ErrDisabled
		}
		c.probe = true
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, Deadline(method))
	defer cancel()
	err := c.conn.Invoke(ctx, "/zroute.dataplane.v1.Dataplane/"+method, in, out, grpc.WaitForReady(true))
	c.mu.Lock()
	defer c.mu.Unlock()
	c.probe = false
	if err != nil {
		c.failures++
		if c.failures >= c.threshold {
			c.openUntil = time.Now().Add(c.cooldown)
		}
	} else if method!="Handshake" {
		c.failures = 0
		c.openUntil = time.Time{}
	}
	return err
}
func (c *Client) Close() {
	if c != nil && c.conn != nil {
		_ = c.conn.Close()
	}
}
