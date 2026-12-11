package recovery

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"
)

func testValkey(t *testing.T) valkey.Client {
	t.Helper()
	binary, err := exec.LookPath("valkey-server")
	if err != nil {
		t.Skip("valkey-server unavailable")
	}
	// Unix socket only: tests never connect to configured production stores.
	dir, err := os.MkdirTemp(os.Getenv("TMPDIR"), "recovery-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "state.sock")
	cmd := exec.Command(binary, "--port", "0", "--unixsocket", socket, "--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--maxmemory-policy", "noeviction")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Valkey did not start")
		}
		time.Sleep(time.Millisecond * 5)
	}
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{"127.0.0.1:1"}, ForceSingleClient: true, DisableCache: true, DisableRetry: true, DialCtxFn: func(ctx context.Context, _ string, d *net.Dialer, _ *tls.Config) (net.Conn, error) {
		return d.DialContext(ctx, "unix", socket)
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestValkeyStateRecovery(t *testing.T) {
	ctx := context.Background()
	client := testValkey(t)
	state := ValkeyState{Client: client}
	if !state.Ready(ctx) {
		t.Fatal("healthy noeviction state unavailable")
	}
	s := &Store{Artifacts: NewMemoryArtifacts(), State: state, TTL: time.Minute}
	ref, err := s.Save(ctx, "tenant", "session", []byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Retrieve(ctx, "tenant", "session", ref)
	if err != nil || string(b) != "original" {
		t.Fatalf("retrieve: %q %v", b, err)
	}
	if _, err := s.Retrieve(ctx, "other", "session", ref); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign: %v", err)
	}
	key := scopeKey("tenant", "session") + ":" + ref
	m, err := state.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	shortened := m
	shortened.ExpiresAt = time.Now().Add(time.Second)
	if err := state.Put(ctx, key, shortened); err != nil {
		t.Fatal(err)
	}
	got, err := state.Get(ctx, key)
	if err != nil || !got.ExpiresAt.Equal(m.ExpiresAt) {
		t.Fatalf("retention shortened: %v %v", got, err)
	}
	collision := m
	collision.Digest = m.Digest[:24] + digestOf([]byte("other"))[24:]
	if err := state.Put(ctx, key, collision); !errors.Is(err, ErrCollision) {
		t.Fatalf("collision: %v", err)
	}
	s.TTL = 15 * time.Millisecond
	short, err := s.Save(ctx, "tenant", "short", []byte("short"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if _, err := s.Retrieve(ctx, "tenant", "short", short); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
	if err := client.Do(ctx, client.B().ConfigSet().ParameterValue().ParameterValue("maxmemory-policy", "allkeys-lfu").Build()).Error(); err != nil {
		t.Fatal(err)
	}
	if state.Ready(ctx) {
		t.Fatal("response-cache eviction policy accepted")
	}
}

func TestValkeyAtomicCollision(t *testing.T) {
	ctx := context.Background()
	state := ValkeyState{Client: testValkey(t)}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, content := range []string{"one", "two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- state.Put(ctx, "collision", Metadata{Digest: digestOf([]byte(content)), ExpiresAt: time.Now().Add(time.Minute)})
		}()
	}
	wg.Wait()
	close(results)
	successes, collisions := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrCollision) {
			collisions++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || collisions != 1 {
		t.Fatalf("successes=%d collisions=%d", successes, collisions)
	}
}
