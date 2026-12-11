package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

type memoryStore struct{ items map[string]Connection }

func (m *memoryStore) Get(_ context.Context, id string) (Connection, error) {
	v, ok := m.items[id]
	if !ok {
		return v, ErrNotFound
	}
	return v, nil
}
func (m *memoryStore) List(context.Context, int, string) ([]Connection, error) {
	v := []Connection{}
	for _, c := range m.items {
		v = append(v, c)
	}
	return v, nil
}
func (m *memoryStore) Save(_ context.Context, c Connection, create bool) (Connection, error) {
	m.items[c.ID] = c
	return c, nil
}
func (m *memoryStore) Delete(_ context.Context, id string) error { delete(m.items, id); return nil }
func TestEncryptionAndCRUD(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	box, err := NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"apiKey":"fake-provider-secret"}`)
	enc, err := box.Encrypt(original, "id")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := box.Decrypt(enc, "id")
	if err != nil || !bytes.Equal(plain, original) {
		t.Fatal("roundtrip")
	}
	if _, err = box.Decrypt(enc, "other-id"); err == nil {
		t.Fatal("cross-record replay")
	}
	enc[len(enc)-1] ^= 1
	if _, err = box.Decrypt(enc, "id"); err == nil {
		t.Fatal("tamper accepted")
	}
	store := &memoryStore{items: map[string]Connection{}}
	r := chi.NewRouter()
	Handler{Store: store, Cipher: box}.Routes(r)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := call("POST", "/api/providers", `{"name":"test","providerId":"literal","authType":"api_key","credentials":{"apiKey":"fake-provider-secret"}}`)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var c Connection
	if err = json.Unmarshal(w.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(w.Body.String(), "fake-provider-secret") || bytes.Contains(store.items[c.ID].Encrypted, []byte("fake-provider-secret")) {
		t.Fatal("secret leaked")
	}
	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("connection", "connection", store.items[c.ID])
	if strings.Contains(logs.String(), "fake-provider-secret") || strings.Contains(logs.String(), "Encrypted") {
		t.Fatal("log leaked")
	}
	if call("GET", "/api/providers/"+c.ID, "").Code != 200 {
		t.Fatal("get")
	}
	w = call("PATCH", "/api/providers/"+c.ID, `{"name":"renamed","credentials":{"apiKey":"replacement-secret"}}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), "replacement-secret") {
		t.Fatal("patch", w.Code)
	}
	if call("PATCH", "/api/providers/"+c.ID, `{"priority":null}`).Code != 400 {
		t.Fatal("null accepted")
	}
	if call("DELETE", "/api/providers/"+c.ID, "").Code != 204 {
		t.Fatal("delete")
	}
	if call("GET", "/api/providers/"+c.ID, "").Code != 404 {
		t.Fatal("missing")
	}
}
