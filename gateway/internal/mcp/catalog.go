package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ToolDef represents a single tool contract entry from contracts/mcp/tools.json.
type ToolDef struct {
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Scopes         []string        `json:"scopes"`
	RequestSchema  json.RawMessage `json:"requestSchema"`
	ResponseSchema json.RawMessage `json:"responseSchema"`
}

// Catalog holds the loaded 44 KEEP MCP tool definitions.
type Catalog struct {
	ContractVersion string    `json:"contractVersion"`
	Tools           []ToolDef `json:"tools"`
	ByName          map[string]ToolDef
}

// LoadCatalog reads and parses contracts/mcp/tools.json from path or standard relative locations.
func LoadCatalog(path string) (*Catalog, error) {
	candidates := []string{path}
	if path == "" {
		candidates = []string{
			"contracts/mcp/tools.json",
			"../contracts/mcp/tools.json",
			"../../contracts/mcp/tools.json",
			"../../../contracts/mcp/tools.json",
		}
	}
	var raw []byte
	var err error
	for _, p := range candidates {
		if p == "" {
			continue
		}
		raw, err = os.ReadFile(filepath.Clean(p))
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("load mcp tools catalog: %w", err)
	}
	var cat Catalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, fmt.Errorf("parse mcp tools catalog: %w", err)
	}
	if len(cat.Tools) == 0 {
		return nil, errors.New("mcp tools catalog is empty")
	}
	cat.ByName = make(map[string]ToolDef, len(cat.Tools))
	for _, t := range cat.Tools {
		cat.ByName[t.Name] = t
	}
	return &cat, nil
}

// AgentSkill describes a read-only entry in the agent-skills catalog facade.
type AgentSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Area        string   `json:"area"`
	Description string   `json:"description"`
	Sources     []string `json:"-"`
	Content     string   `json:"-"`
}

var staticAgentSkills = []AgentSkill{
	{
		ID:          "routing-combos",
		Name:        "Routing & Combos",
		Category:    "api",
		Area:        "routing",
		Description: "Create, inspect, and switch model fallback combos and routing strategies.",
		Sources:     []string{"api", "mcp", "cli"},
		Content:     "# Routing & Combos\n\nUse `omniroute_list_combos`, `omniroute_create_combo`, `omniroute_switch_combo`, and `omniroute_set_routing_strategy` to manage resilient fallback chains.",
	},
	{
		ID:          "compression-safe",
		Name:        "Adaptive Safe Compression",
		Category:    "config",
		Area:        "compression",
		Description: "Inspect, preview, and compare qualified compression engines without mutating protected prefixes.",
		Sources:     []string{"api", "mcp", "cli"},
		Content:     "# Adaptive Safe Compression\n\nUse `omniroute_compression_status`, `omniroute_compression_preview`, and `omniroute_compression_compare` to evaluate `headroom`, `rtk`, `lite`, `tool-schema`, and `session-dedup`.",
	},
	{
		ID:          "ccr-recovery",
		Name:        "Authorized CCR Recovery",
		Category:    "api",
		Area:        "recovery",
		Description: "Retrieve tenant- and session-scoped original tool outputs before or after lossy compression.",
		Sources:     []string{"api", "mcp"},
		Content:     "# Authorized CCR Recovery\n\nUse `omniroute_ccr_retrieve` with a 24-hex reference and `omniroute_ccr_stats` to inspect recoverable originals.",
	},
	{
		ID:          "quota-observability",
		Name:        "Quota & Usage Analytics",
		Category:    "cli",
		Area:        "observability",
		Description: "Check provider quota windows, session snapshots, and cost reports.",
		Sources:     []string{"api", "mcp", "cli"},
		Content:     "# Quota & Usage Analytics\n\nUse `omniroute_check_quota`, `omniroute_cost_report`, and `omniroute_get_session_snapshot` for usage and budget visibility.",
	},
	{
		ID:          "obsidian-readonly",
		Name:        "Obsidian Vault Read Facade",
		Category:    "config",
		Area:        "integrations",
		Description: "Read-only search, note inspection, and vault listing via Local REST API.",
		Sources:     []string{"mcp", "config"},
		Content:     "# Obsidian Vault Read Facade\n\nUse `obsidian_check_status`, `obsidian_search_simple`, `obsidian_read_note`, `obsidian_list_vault`, and `obsidian_get_active_file`.",
	},
}

// EngineState holds runtime configuration and metadata for a compression engine.
type EngineState struct {
	ID               string         `json:"id"`
	Owner            string         `json:"owner"`
	Implementation   string         `json:"implementation"`
	Enabled          bool           `json:"enabled"`
	Qualified        bool           `json:"qualified"`
	Lossy            bool           `json:"lossy"`
	Neural           bool           `json:"neural"`
	Config           map[string]any `json:"config"`
	ConfigSchema     map[string]any `json:"configSchema"`
	SupportedPresets []string       `json:"supportedPresets"`
}

// CompressionRegistry tracks the contract-defined compression engines and policy state.
type CompressionRegistry struct {
	mu              sync.RWMutex
	profile         string
	defaultEngine   string
	engines         map[string]*EngineState
	combos          []map[string]any
	budgetGuard     map[string]any
	resilienceProf  string
}

func newCompressionRegistry() *CompressionRegistry {
	engines := map[string]*EngineState{
		"headroom": {
			ID:             "headroom",
			Owner:          "rust",
			Implementation: "rust-v1",
			Enabled:        true,
			Qualified:      true,
			Lossy:          false,
			Neural:         false,
			Config:         map[string]any{"minRows": 4},
			ConfigSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"minRows": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000},
				},
			},
			SupportedPresets: []string{"default"},
		},
		"rtk": {
			ID:             "rtk",
			Owner:          "rust",
			Implementation: "rust-v1",
			Enabled:        false,
			Qualified:      true,
			Lossy:          true,
			Neural:         false,
			Config:         map[string]any{"preserveErrors": true},
			ConfigSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"preserveErrors": map[string]any{"type": "boolean"},
				},
			},
			SupportedPresets: []string{"default"},
		},
		"lite": {
			ID:             "lite",
			Owner:          "rust",
			Implementation: "rust-v1",
			Enabled:        true,
			Qualified:      true,
			Lossy:          false,
			Neural:         false,
			Config:         map[string]any{},
			ConfigSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties":           map[string]any{},
			},
			SupportedPresets: []string{"default"},
		},
		"tool-schema": {
			ID:             "tool-schema",
			Owner:          "rust",
			Implementation: "rust-v1",
			Enabled:        false,
			Qualified:      false,
			Lossy:          false,
			Neural:         false,
			Config:         map[string]any{},
			ConfigSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties":           map[string]any{},
			},
			SupportedPresets: []string{},
		},
		"session-dedup": {
			ID:             "session-dedup",
			Owner:          "rust",
			Implementation: "rust-v1",
			Enabled:        false,
			Qualified:      true,
			Lossy:          true,
			Neural:         false,
			Config:         map[string]any{},
			ConfigSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties":           map[string]any{},
			},
			SupportedPresets: []string{},
		},
		"caveman": {
			ID:             "caveman",
			Owner:          "go",
			Implementation: "trim2-unqualified",
			Enabled:        false,
			Qualified:      false,
			Lossy:          true,
			Neural:         false,
			Config:         map[string]any{},
			ConfigSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties":           map[string]any{},
			},
			SupportedPresets: []string{},
		},
	}
	return &CompressionRegistry{
		profile:        "Adaptive Safe",
		defaultEngine:  "off",
		engines:        engines,
		resilienceProf: "balanced",
		budgetGuard: map[string]any{
			"maxCost":       0.0,
			"action":        "alert",
			"degradeToTier": nil,
		},
		combos: []map[string]any{
			{"id": "adaptive-safe", "name": "Adaptive Safe", "candidates": []string{"headroom", "lite"}, "selection": "one_per_block"},
		},
	}
}

func (r *CompressionRegistry) listEngines() []EngineState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]EngineState, 0, len(r.engines))
	for _, e := range r.engines {
		out = append(out, cloneEngine(e))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (r *CompressionRegistry) getEngine(id string) (EngineState, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.engines[id]
	if !ok {
		return EngineState{}, false
	}
	return cloneEngine(e), true
}

func cloneEngine(e *EngineState) EngineState {
	c := *e
	c.Config = make(map[string]any, len(e.Config))
	for k, v := range e.Config {
		c.Config[k] = v
	}
	c.SupportedPresets = make([]string, len(e.SupportedPresets))
	copy(c.SupportedPresets, e.SupportedPresets)
	return c
}

func isForbiddenConfigValue(k string, v any) bool {
	lk := strings.ToLower(k)
	if lk == "modelpath" || strings.Contains(lk, "path") || strings.Contains(lk, "url") || strings.Contains(lk, "hook") || strings.Contains(lk, "command") || strings.Contains(lk, "exec") {
		return true
	}
	if s, ok := v.(string); ok {
		ls := strings.ToLower(strings.TrimSpace(s))
		if strings.HasPrefix(ls, "http://") || strings.HasPrefix(ls, "https://") || strings.HasPrefix(ls, "/") || strings.Contains(ls, "..") {
			return true
		}
	}
	return false
}

// sanitizeSchemaForRE2 strips ECMA-262 lookaround regex patterns (e.g. "(?!")
// that Go's RE2 engine cannot compile; runtime handlers enforce those checks directly.
func sanitizeSchemaForRE2(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !strings.Contains(string(raw), "(?") {
		return raw
	}
	var doc any
	if json.Unmarshal(raw, &doc) != nil {
		return raw
	}
	stripLookaround(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return out
}

func stripLookaround(v any) {
	switch node := v.(type) {
	case map[string]any:
		if p, ok := node["pattern"].(string); ok && strings.Contains(p, "(?") {
			delete(node, "pattern")
		}
		for _, child := range node {
			stripLookaround(child)
		}
	case []any:
		for _, child := range node {
			stripLookaround(child)
		}
	}
}
