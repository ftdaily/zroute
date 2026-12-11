package auth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

type memoryKeys struct{ items map[string]Key }

func (m *memoryKeys) Get(_ context.Context, id string) (Key, error) {
	k, ok := m.items[id]
	if !ok {
		return Key{}, ErrNotFound
	}
	return k, nil
}
func (m *memoryKeys) List(context.Context, int, string) ([]Key, error) {
	out := []Key{}
	for _, k := range m.items {
		out = append(out, k)
	}
	return out, nil
}
func (m *memoryKeys) Create(_ context.Context, k Key) (Key, error) { m.items[k.ID] = k; return k, nil }
func (m *memoryKeys) Update(_ context.Context, k Key) (Key, error) {
	k.Revision++
	m.items[k.ID] = k
	return k, nil
}
func (m *memoryKeys) Delete(_ context.Context, id string) error { delete(m.items, id); return nil }
func TestKeyCRUDAndHashOnly(t *testing.T) {
	store := &memoryKeys{items: map[string]Key{}}
	r := chi.NewRouter()
	Handler{Store: store}.Routes(r)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, path, strings.NewReader(body))
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	w := request("POST", "/api/keys", `{"name":"local","allowedModels":["p/model"]}`)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var issued struct {
		Key    Key    `json:"key"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	if issued.Secret == "" {
		t.Fatal("missing one-time key")
	}
	hash := sha256.Sum256([]byte(issued.Secret))
	if string(store.items[issued.Key.ID].Hash) != string(hash[:]) {
		t.Fatal("not hashed")
	}
	w = request("GET", "/api/keys/"+issued.Key.ID, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), issued.Secret) || strings.Contains(w.Body.String(), "Hash") {
		t.Fatal("read leaked secret", w.Body.String())
	}
	w = request("PATCH", "/api/keys/"+issued.Key.ID, `{"status":"banned"}`)
	if w.Code != 200 || store.items[issued.Key.ID].Status != "banned" {
		t.Fatal(w.Code)
	}
	w = request("PATCH", "/api/keys/"+issued.Key.ID, `{}`)
	if w.Code != 400 {
		t.Fatal("empty patch accepted")
	}
	w = request("PATCH", "/api/keys/"+issued.Key.ID, `{"name":null}`)
	if w.Code != 400 {
		t.Fatal("null accepted")
	}
	w = request("PATCH", "/api/keys/"+issued.Key.ID, `{"status":null}`)
	if w.Code != 400 {
		t.Fatal("null status accepted")
	}
	w = request("PATCH", "/api/keys/"+issued.Key.ID, `{"statusReason":"audit reason"}`)
	if w.Code != 200 || store.items[issued.Key.ID].StatusReason == nil || *store.items[issued.Key.ID].StatusReason != "audit reason" {
		t.Fatal("status reason not persisted")
	}
	w = request("POST", "/api/keys", `{"name":"a","name":"b"}`)
	if w.Code != 400 {
		t.Fatal("duplicate key accepted")
	}
	w = request("DELETE", "/api/keys/"+issued.Key.ID, "")
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	if request("GET", "/api/keys/"+issued.Key.ID, "").Code != 404 {
		t.Fatal("delete failed")
	}
}
func TestKeyMutationInvalidationFailure(t *testing.T) {
	id := "11111111-1111-4111-8111-111111111111"
	store := &memoryKeys{items: map[string]Key{id: {ID: id, Name: "test", Status: "active", Hash: make([]byte, 32), Revision: 1}}}
	state := &fakeState{err: errors.New("down")}
	r := chi.NewRouter()
	Handler{Store: store, State: state}.Routes(r)
	req := httptest.NewRequest(http.MethodPatch, "/api/keys/"+id, strings.NewReader(`{"status":"banned"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 503 || store.items[id].Status != "banned" || state.invalidations != 1 {
		t.Fatal("unsafe invalidation", w.Code)
	}
}
