package logs

import (
	"context"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"net/http/httptest"
	"testing"
	"time"
)

type readStore struct {
	q       Query
	records []Record
	err     error
}

func (s *readStore) List(_ context.Context, q Query) ([]Record, error) {
	s.q = q
	if q.Source == "archive" {
		return nil, ErrArchiveUnavailable
	}
	return s.records, s.err
}
func (s *readStore) Get(_ context.Context, id string, at time.Time) (Record, error) {
	s.q.AfterID = id
	s.q.AfterTime = at
	if len(s.records) == 0 {
		return Record{}, ErrNotFound
	}
	return s.records[0], s.err
}
func TestHTTPValidationRedactionAndCursor(t *testing.T) {
	s := &readStore{records: []Record{{ID: "00000000-0000-4000-8000-000000000001", CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), RequestID: "r1", RequestBody: json.RawMessage(`{"api_key":"never-return","safe":true}`)}, {ID: "00000000-0000-4000-8000-000000000002", RequestID: "r2"}}}
	router := chi.NewRouter()
	Handler{Store: s}.Routes(router)
	for _, path := range []string{"?limit=0", "?limit=101", "?cursor=broken", "?from=2026-12-10T00:00:00Z&to=2026-12-01T00:00:00Z", "?apiKeyId=no", "?source=no", "/not-uuid?createdAt=2026-12-01T00:00:00Z", "/00000000-0000-4000-8000-000000000001"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/call-logs"+path, nil))
		if w.Code != 400 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/call-logs?limit=1&source=hot", nil))
	var out struct {
		Items      []Record
		NextCursor *string
	}
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
		t.Fatal(e)
	}
	if w.Code != 200 || len(out.Items) != 1 || out.NextCursor == nil || string(out.Items[0].RequestBody) != `{"safe":true}` {
		t.Fatalf("response %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/call-logs?source=hot&cursor="+*out.NextCursor, nil))
	if w.Code != 200 || s.q.AfterID != out.Items[0].ID || !s.q.AfterTime.Equal(out.Items[0].CreatedAt) {
		t.Fatalf("cursor %d %+v", w.Code, s.q)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/usage/call-logs?source=archive", nil))
	if w.Code != 503 {
		t.Fatalf("archive %d", w.Code)
	}
}
