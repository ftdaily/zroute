package combo

import (
	"context"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"net/http/httptest"
	"strings"
	"testing"
)

type memory struct{ items map[string]Combo }

func (m *memory) Get(_ context.Context, id string) (Combo, error) {
	for _, c := range m.items {
		if c.ID == id || c.Name == id {
			return c, nil
		}
	}
	return Combo{}, ErrNotFound
}
func (m *memory) List(context.Context, int, string) ([]Combo, error) {
	out := []Combo{}
	for _, c := range m.items {
		out = append(out, c)
	}
	return out, nil
}
func (m *memory) Save(_ context.Context, c Combo, create bool) (Combo, error) {
	m.items[c.ID] = c
	return c, nil
}
func (m *memory) Delete(_ context.Context, id string) error { delete(m.items, id); return nil }
func TestCRUDResolve(t *testing.T) {
	s := &memory{items: map[string]Combo{}}
	r := chi.NewRouter()
	Handler{Store: s}.Routes(r)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := call("POST", "/api/combos", `{"name":"fallback","strategy":"priority","models":[{"provider":"openai","model":"first"},{"provider":"openai","model":"second"}]}`)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var c Combo
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	plan, err := (Resolver{Store: s}).Resolve(context.Background(), "fallback")
	if err != nil || len(plan.Steps) != 2 || plan.Steps[1].Model != "second" {
		t.Fatal(plan, err)
	}
	if call("PATCH", "/api/combos/"+c.ID, `{"enabled":false}`).Code != 200 {
		t.Fatal("patch")
	}
	if _, err = (Resolver{Store: s}).Resolve(context.Background(), "fallback"); err == nil {
		t.Fatal("disabled combo resolved")
	}
	if call("PATCH", "/api/combos/"+c.ID, `{"models":[]}`).Code != 400 {
		t.Fatal("empty steps")
	}
	if call("DELETE", "/api/combos/"+c.ID, "").Code != 204 {
		t.Fatal("delete")
	}
}
