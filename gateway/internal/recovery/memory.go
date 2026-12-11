package recovery

import (
	"context"
	"sync"
	"time"
)

type memoryArtifact struct {
	bytes   []byte
	expires time.Time
}

// MemoryArtifacts is process-local test backing only; it is not durable Garage.
type MemoryArtifacts struct {
	mu      sync.Mutex
	entries map[string]memoryArtifact
}

func NewMemoryArtifacts() *MemoryArtifacts                { return &MemoryArtifacts{} }
func (m *MemoryArtifacts) Ready(ctx context.Context) bool { return m != nil && ctx.Err() == nil }
func (m *MemoryArtifacts) Put(ctx context.Context, key string, b []byte, expires time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[string]memoryArtifact)
	}
	old := m.entries[key]
	if old.expires.After(expires) {
		expires = old.expires
	}
	m.entries[key] = memoryArtifact{append([]byte(nil), b...), expires}
	return nil
}
func (m *MemoryArtifacts) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[key]
	if !ok || !time.Now().Before(e.expires) {
		delete(m.entries, key)
		return nil, ErrNotFound
	}
	return append([]byte(nil), e.bytes...), nil
}

// MemoryState is process-local test metadata, independent of response caches.
type MemoryState struct {
	mu      sync.Mutex
	entries map[string]Metadata
}

func NewMemoryState() *MemoryState                    { return &MemoryState{} }
func (m *MemoryState) Ready(ctx context.Context) bool { return m != nil && ctx.Err() == nil }
func (m *MemoryState) Put(ctx context.Context, key string, metadata Metadata) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[string]Metadata)
	}
	if old, ok := m.entries[key]; ok && time.Now().Before(old.ExpiresAt) {
		if old.Digest != metadata.Digest {
			return ErrCollision
		}
		if old.ExpiresAt.After(metadata.ExpiresAt) {
			metadata.ExpiresAt = old.ExpiresAt
		}
	}
	m.entries[key] = metadata
	return nil
}
func (m *MemoryState) Get(ctx context.Context, key string) (Metadata, error) {
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[key]
	if !ok || !time.Now().Before(e.ExpiresAt) {
		delete(m.entries, key)
		return Metadata{}, ErrNotFound
	}
	return e, nil
}
