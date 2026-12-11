package recovery

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

type artifactOverride struct {
	ArtifactStore
	get   func(context.Context, string) ([]byte, error)
	put   func(context.Context, string, []byte, time.Time) error
	ready bool
}

func (a artifactOverride) Ready(context.Context) bool { return a.ready }
func (a artifactOverride) Get(ctx context.Context, key string) ([]byte, error) {
	if a.get != nil {
		return a.get(ctx, key)
	}
	return a.ArtifactStore.Get(ctx, key)
}
func (a artifactOverride) Put(ctx context.Context, key string, b []byte, expires time.Time) error {
	if a.put != nil {
		return a.put(ctx, key, b, expires)
	}
	return a.ArtifactStore.Put(ctx, key, b, expires)
}

func TestRejectsCorruptOriginal(t *testing.T) {
	ctx := context.Background()
	artifacts := NewMemoryArtifacts()
	s := &Store{Artifacts: artifacts, State: NewMemoryState(), TTL: time.Minute}
	ref, err := s.Save(ctx, "t", "s", []byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	s.Artifacts = artifactOverride{ArtifactStore: artifacts, ready: true, get: func(context.Context, string) ([]byte, error) { return []byte("corrupt"), nil }}
	if _, err := s.Retrieve(ctx, "t", "s", ref); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("corrupt original: %v", err)
	}
}

func TestVerifiesArtifactBeforePublishingReference(t *testing.T) {
	ctx := context.Background()
	state := NewMemoryState()
	artifacts := artifactOverride{ready: true, put: func(context.Context, string, []byte, time.Time) error { return nil }, get: func(context.Context, string) ([]byte, error) { return []byte("corrupt"), nil }}
	s := &Store{Artifacts: artifacts, State: state, TTL: time.Minute}
	if ref, err := s.Save(ctx, "t", "s", []byte("original")); ref != "" || !errors.Is(err, ErrIntegrity) {
		t.Fatalf("unverified publication: %q %v", ref, err)
	}
	if len(state.entries) != 0 {
		t.Fatal("metadata published before verification")
	}
}

func TestSaveRetrieveScopedOriginal(t *testing.T) {
	ctx := context.Background()
	s := &Store{Artifacts: NewMemoryArtifacts(), State: NewMemoryState(), TTL: time.Minute}
	original := []byte("\x00 original\n\xff")
	ref, err := s.Save(ctx, "tenant", "session", original)
	if err != nil {
		t.Fatal(err)
	}
	if len(ref) != 24 {
		t.Fatalf("reference length: %d", len(ref))
	}
	if _, err := hex.DecodeString(ref); err != nil {
		t.Fatal(err)
	}
	original[0] = 'x'
	got, err := s.Retrieve(ctx, "tenant", "session", ref)
	if err != nil || !bytes.Equal(got, []byte("\x00 original\n\xff")) {
		t.Fatalf("original: %q, %v", got, err)
	}
	got[0] = 'x'
	got, err = s.Retrieve(ctx, "tenant", "session", ref)
	if err != nil || got[0] != 0 {
		t.Fatalf("read alias: %q, %v", got, err)
	}
	for _, scope := range [][2]string{{"other", "session"}, {"tenant", "other"}, {"tenant:session", ""}} {
		if _, err := s.Retrieve(ctx, scope[0], scope[1], ref); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign scope: %v", err)
		}
	}
}

func TestMetadataAndReferenceValidation(t *testing.T) {
	ctx := context.Background()
	state := NewMemoryState()
	s := &Store{Artifacts: NewMemoryArtifacts(), State: state, TTL: time.Minute}
	ref, err := s.Save(ctx, "t", "s", []byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	key := scopeKey("t", "s") + ":" + ref
	m := state.entries[key]
	m.ExpiresAt = time.Now().Add(-time.Second)
	// Expired metadata must be rejected even if a backing returns it.
	s.State = fixedState{Metadata: m}
	if _, err := s.Retrieve(ctx, "t", "s", ref); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired metadata: %v", err)
	}
	m.ExpiresAt = time.Now().Add(time.Minute)
	m.Digest = digestOf([]byte("different"))
	s.State = fixedState{Metadata: m}
	if _, err := s.Retrieve(ctx, "t", "s", ref); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("digest/ref mismatch: %v", err)
	}
	m.Digest = digestOf([]byte("original"))
	s.State = fixedState{Metadata: m}
	for _, bad := range []string{"", ref + "0", ref[:23], " " + ref, strings.Repeat("g", 24)} {
		if _, err := s.Retrieve(ctx, "t", "s", bad); !errors.Is(err, ErrNotFound) {
			t.Fatalf("literal invalid/unknown reference %q: %v", bad, err)
		}
	}
}

func TestScopeFramingPreservesBytes(t *testing.T) {
 if scopeKey("\xff", "s") == scopeKey("\xfe", "s") { t.Fatal("invalid UTF-8 tenant bytes collide") }
 if scopeKey("a:b", "c") == scopeKey("a", "b:c") { t.Fatal("delimiter collision") }
}

func TestDoesNotPublishExpiredReference(t *testing.T) {
 artifacts := NewMemoryArtifacts()
 s := &Store{Artifacts: artifactOverride{ArtifactStore:artifacts,ready:true,get:func(ctx context.Context,key string)([]byte,error){b,err:=artifacts.Get(ctx,key);time.Sleep(20*time.Millisecond);return b,err}},State:NewMemoryState(),TTL:10*time.Millisecond}
 if ref,err:=s.Save(context.Background(),"t","s",[]byte("original"));ref!=""||err==nil{t.Fatalf("expired publication: %q %v",ref,err)}
}

func TestRetrievalRejectsExpiryDuringArtifactRead(t *testing.T) {
 artifacts:=NewMemoryArtifacts()
 s:=&Store{Artifacts:artifacts,State:NewMemoryState(),TTL:time.Minute}
 ref,err:=s.Save(context.Background(),"t","s",[]byte("original"));if err!=nil{t.Fatal(err)}
 s.State=fixedState{Metadata:Metadata{Digest:digestOf([]byte("original")),ExpiresAt:time.Now().Add(10*time.Millisecond)}}
 s.Artifacts=artifactOverride{ArtifactStore:artifacts,ready:true,get:func(ctx context.Context,key string)([]byte,error){b,err:=artifacts.Get(ctx,key);time.Sleep(20*time.Millisecond);return b,err}}
 if _,err:=s.Retrieve(context.Background(),"t","s",ref);!errors.Is(err,ErrNotFound){t.Fatalf("expired during read: %v",err)}
}

type fixedState struct {
	Metadata
	err  error
	down bool
}

func (f fixedState) Ready(context.Context) bool                    { return !f.down }
func (f fixedState) Put(context.Context, string, Metadata) error   { return f.err }
func (f fixedState) Get(context.Context, string) (Metadata, error) { return f.Metadata, f.err }
