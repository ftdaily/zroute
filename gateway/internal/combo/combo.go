package combo

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strings"
	"time"
	"zroute/gateway/internal/executor"
	"zroute/gateway/internal/httpx"
)

var ErrNotFound = errors.New("combo not found")
var ErrConflict = errors.New("combo conflict")

type Model struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

func (m *Model) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 || fields["provider"] == nil || fields["model"] == nil {
		return errors.New("invalid combo model")
	}
	if string(fields["provider"]) == "null" || string(fields["model"]) == "null" {
		return errors.New("invalid combo model")
	}
	type value Model
	return json.Unmarshal(raw, (*value)(m))
}

type Combo struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Strategy     string    `json:"strategy"`
	AutoStrategy string    `json:"autoRoutingStrategy,omitempty"`
	Enabled      bool      `json:"enabled"`
	AutoCombo    bool      `json:"autoCombo"`
	Models       []Model   `json:"models"`
	UpdatedAt    time.Time `json:"-"`
}
type Store interface {
	Get(context.Context, string) (Combo, error)
	List(context.Context, int, string) ([]Combo, error)
	Save(context.Context, Combo, bool) (Combo, error)
	Delete(context.Context, string) error
}
type Resolver struct{ Store Store }

func (r Resolver) Resolve(ctx context.Context, name string) (executor.Plan, error) {
	if r.Store == nil {
		return executor.Plan{}, errors.New("combo store unavailable")
	}
	c, err := r.Store.Get(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return executor.Plan{}, executor.ErrNoCombo
	}
	if err != nil {
		return executor.Plan{}, err
	}
	if !c.Enabled {
		return executor.Plan{}, errors.New("combo disabled")
	}
	plan := executor.Plan{ID: c.ID}
	for _, m := range c.Models {
		plan.Steps = append(plan.Steps, executor.Step{Provider: m.Provider, Model: m.Model})
	}
	return plan, nil
}

type Handler struct{ Store Store }

func (h Handler) Routes(r chi.Router) {
	r.Get("/api/combos", h.list)
	r.Post("/api/combos", h.create)
	r.Get("/api/combos/{id}", h.get)
	r.Patch("/api/combos/{id}", h.patch)
	r.Delete("/api/combos/{id}", h.delete)
}
func failure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, 404, "NOT_FOUND")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, 409, "CONFLICT")
	default:
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
	}
}
func (h Handler) load(w http.ResponseWriter, r *http.Request) (Combo, bool) {
	if h.Store == nil {
		failure(w, errors.New("disabled"))
		return Combo{}, false
	}
	id := chi.URLParam(r, "id")
	if !httpx.UUID(id) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return Combo{}, false
	}
	c, err := h.Store.Get(r.Context(), id)
	if err != nil {
		failure(w, err)
		return c, false
	}
	return c, true
}
func (h Handler) get(w http.ResponseWriter, r *http.Request) {
	if c, ok := h.load(w, r); ok {
		httpx.JSON(w, 200, c)
	}
}
func (h Handler) list(w http.ResponseWriter, r *http.Request) {
	n, after, err := httpx.Page(r)
	if err != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		failure(w, errors.New("disabled"))
		return
	}
	items, err := h.Store.List(r.Context(), n+1, after)
	if err != nil {
		failure(w, err)
		return
	}
	var cursor *string
	if len(items) > n {
		items = items[:n]
		cursor = httpx.Cursor(items[n-1].ID)
	}
	if items == nil {
		items = []Combo{}
	}
	httpx.JSON(w, 200, map[string]any{"items": items, "nextCursor": cursor})
}
func valid(c Combo) bool {
	if !httpx.Text(c.Name, 1, 100) || len(c.Models) == 0 {
		return false
	}
	if !strings.Contains("|priority|weighted|round-robin|context-relay|fill-first|p2c|random|least-used|cost-optimized|reset-aware|reset-window|expiry-first|headroom|quota-weighted|strict-random|auto|lkgp|context-optimized|cache-optimized|fusion|pipeline|jev|", "|"+c.Strategy+"|") {
		return false
	}
	if c.AutoStrategy != "" && !strings.Contains("|rules|score|cost|eco|latency|fast|sla-aware|sla|lkgp|nadir|decision|", "|"+c.AutoStrategy+"|") {
		return false
	}
	for _, m := range c.Models {
		if !httpx.Text(m.Provider, 1, 256) || !httpx.Text(m.Model, 1, 256) {
			return false
		}
	}
	return true
}
func (h Handler) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         string  `json:"name"`
		Strategy     string  `json:"strategy"`
		AutoStrategy string  `json:"autoRoutingStrategy"`
		Enabled      *bool   `json:"enabled"`
		AutoCombo    bool    `json:"autoCombo"`
		Models       []Model `json:"models"`
	}
	if httpx.Decode(w, r, &in) != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	c := Combo{ID: httpx.ID(), Name: in.Name, Strategy: in.Strategy, AutoStrategy: in.AutoStrategy, Enabled: true, AutoCombo: in.AutoCombo, Models: in.Models}
	if c.Strategy == "" {
		c.Strategy = "priority"
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if !valid(c) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if h.Store == nil {
		failure(w, errors.New("disabled"))
		return
	}
	c, err := h.Store.Save(r.Context(), c, true)
	if err != nil {
		failure(w, err)
		return
	}
	httpx.JSON(w, 201, c)
}
func (h Handler) patch(w http.ResponseWriter, r *http.Request) {
	c, ok := h.load(w, r)
	if !ok {
		return
	}
	var fields map[string]json.RawMessage
	if httpx.Decode(w, r, &fields) != nil || len(fields) == 0 {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	for k, v := range fields {
		if string(v) == "null" {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
		var err error
		switch k {
		case "name":
			err = json.Unmarshal(v, &c.Name)
		case "strategy":
			err = json.Unmarshal(v, &c.Strategy)
		case "autoRoutingStrategy":
			err = json.Unmarshal(v, &c.AutoStrategy)
		case "enabled":
			err = json.Unmarshal(v, &c.Enabled)
		case "autoCombo":
			err = json.Unmarshal(v, &c.AutoCombo)
		case "models":
			err = json.Unmarshal(v, &c.Models)
			if err == nil {
				var models []map[string]json.RawMessage
				_ = json.Unmarshal(v, &models)
				for _, m := range models {
					if len(m) != 2 || m["provider"] == nil || m["model"] == nil {
						err = errors.New("unknown model field")
					}
				}
			}
		default:
			err = errors.New("unknown field")
		}
		if err != nil {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	if !valid(c) {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	c, err := h.Store.Save(r.Context(), c, false)
	if err != nil {
		failure(w, err)
		return
	}
	httpx.JSON(w, 200, c)
}
func (h Handler) delete(w http.ResponseWriter, r *http.Request) {
	c, ok := h.load(w, r)
	if !ok {
		return
	}
	if err := h.Store.Delete(r.Context(), c.ID); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}

type PGStore struct{ Pool *pgxpool.Pool }

const columns = "id::text,name,steps,strategy,auto_combo,enabled,updated_at"

func scan(row pgx.Row) (Combo, error) {
	var c Combo
	var steps []byte
	err := row.Scan(&c.ID, &c.Name, &steps, &c.Strategy, &c.AutoCombo, &c.Enabled, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	var stored []struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Auto     string `json:"autoRoutingStrategy"`
	}
	if err = json.Unmarshal(steps, &stored); err != nil {
		return c, err
	}
	for _, m := range stored {
		c.Models = append(c.Models, Model{Provider: m.Provider, Model: m.Model})
	}
	if len(stored) > 0 {
		c.AutoStrategy = stored[0].Auto
	}
	return c, nil
}
func (s PGStore) Get(ctx context.Context, id string) (Combo, error) {
	return scan(s.Pool.QueryRow(ctx, "SELECT "+columns+" FROM combos WHERE id::text=$1 OR name=$1 ORDER BY (id::text=$1) DESC LIMIT 1", id))
}
func (s PGStore) List(ctx context.Context, n int, after string) ([]Combo, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+columns+" FROM combos WHERE ($1='' OR id::text>$1) ORDER BY id LIMIT $2", after, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Combo{}
	for rows.Next() {
		c, e := scan(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (s PGStore) Save(ctx context.Context, c Combo, create bool) (Combo, error) {
	steps, _ := json.Marshal(c.Models)
	if c.AutoStrategy != "" {
		var models []map[string]any
		_ = json.Unmarshal(steps, &models)
		for _, m := range models {
			m["autoRoutingStrategy"] = c.AutoStrategy
		}
		steps, _ = json.Marshal(models)
	}
	var row pgx.Row
	if create {
		row = s.Pool.QueryRow(ctx, "INSERT INTO combos(id,name,steps,strategy,auto_combo,enabled) VALUES($1,$2,$3,$4,$5,$6) RETURNING "+columns, c.ID, c.Name, steps, c.Strategy, c.AutoCombo, c.Enabled)
	} else {
		row = s.Pool.QueryRow(ctx, "UPDATE combos SET name=$2,steps=$3,strategy=$4,auto_combo=$5,enabled=$6,updated_at=clock_timestamp() WHERE id=$1 AND updated_at=$7 RETURNING "+columns, c.ID, c.Name, steps, c.Strategy, c.AutoCombo, c.Enabled, c.UpdatedAt)
	}
	out, err := scan(row)
	var pgerr *pgconn.PgError
	if errors.As(err, &pgerr) && pgerr.Code == "23505" {
		return out, ErrConflict
	}
	if !create && errors.Is(err, ErrNotFound) {
		if _, e := s.Get(ctx, c.ID); e == nil {
			return out, ErrConflict
		}
	}
	return out, err
}
func (s PGStore) Delete(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, "DELETE FROM combos WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
