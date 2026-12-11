package registry

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"zroute/gateway/internal/httpx"
)

type Model struct {
	ID           string   `json:"id"`
	Aliases      []string `json:"aliases"`
	TargetFormat string   `json:"targetFormat"`
}
type Provider struct {
	ID                string  `json:"id"`
	Alias             string  `json:"alias"`
	Archetype         string  `json:"archetype"`
	Format            string  `json:"translatorFormat"`
	BaseURL           string  `json:"baseUrl"`
	ChatPath          string  `json:"chatPath"`
	Suffix            string  `json:"urlSuffix"`
	RequiresCustom    bool    `json:"requiresCustomBaseUrl"`
	PassthroughModels bool    `json:"passthroughModels"`
	Models            []Model `json:"models"`
	Auth              struct {
		Type       string `json:"type"`
		Header     string `json:"header"`
		Prefix     string `json:"prefix"`
		DualBearer bool   `json:"dualBearerFallbackOnNonOfficial"`
	} `json:"auth"`
	Headers map[string]string `json:"staticHeaders"`
	Beta    struct {
		Static     []string `json:"static"`
		Allowlist  []string `json:"clientAllowlist"`
		Seed       bool     `json:"seedWhenAbsent"`
		SkillsGate bool     `json:"skillsBetaGate"`
	} `json:"anthropicBeta"`
	Identity Identity `json:"identity"`
	Wire     struct {
		Enabled    bool `json:"enabled"`
		Signing    bool `json:"cchSigning"`
		Billing    bool `json:"injectBillingHeader"`
		Sentinel   bool `json:"injectSentinel"`
		Metadata   bool `json:"injectMetadataUserId"`
		CloakTools bool `json:"cloakTools"`
	} `json:"claudeCodeWireImage"`
	Streaming struct {
		Force        bool `json:"forceStream"`
		IncludeUsage bool `json:"injectStreamIncludeUsage"`
		StripOptions bool `json:"stripStreamOptions"`
	} `json:"streaming"`
}
type Registry struct{ providers map[string]Provider }

func Load(dir string) (*Registry, error) {
	if dir == "" {
		dir = "../contracts/registry/providers"
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		return nil, errors.New("provider registry unavailable")
	}
	r := &Registry{providers: map[string]Provider{}}
	for _, f := range files {
		raw, e := os.ReadFile(f)
		if e != nil {
			return nil, errors.New("provider registry unreadable")
		}
		var fields map[string]json.RawMessage
		if httpx.ValidateJSON(raw) != nil || json.Unmarshal(raw, &fields) != nil {
			return nil, errors.New("invalid provider JSON")
		}
		for _, name := range []string{"id", "archetype", "baseUrl", "auth", "models", "capabilities", "translatorFormat"} {
			if len(fields[name]) == 0 || string(fields[name]) == "null" {
				return nil, errors.New("missing registry field")
			}
		}
		var capabilities map[string]bool
		if json.Unmarshal(fields["capabilities"], &capabilities) != nil {
			return nil, errors.New("invalid capabilities")
		}
		for _, name := range []string{"stream", "tools", "vision", "reasoning"} {
			if _, ok := capabilities[name]; !ok {
				return nil, errors.New("missing capability")
			}
		}
		var p Provider
		if json.Unmarshal(raw, &p) != nil || !valid(p) {
			return nil, errors.New("invalid provider registry entry")
		}
		if p.Archetype == "cc" {
			identity, err := p.Identity.Resolved()
			if err != nil {
				return nil, err
			}
			p.Identity = identity
		}
		if _, ok := r.providers[p.ID]; ok {
			return nil, errors.New("duplicate provider registry ID")
		}
		r.providers[p.ID] = p
	}
	return r, nil
}
func valid(p Provider) bool {
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`).MatchString(p.ID) {
		return false
	}
	switch p.Archetype {
	case "openai", "anthropic", "cc", "responses":
	default:
		return false
	}
	switch p.Format {
	case "openai", "claude", "openai-responses":
	default:
		return false
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	if p.Auth.Header != "Authorization" && p.Auth.Header != "x-api-key" {
		return false
	}
	if p.Auth.Type != "bearer" && p.Auth.Type != "x-api-key" && p.Auth.Type != "oauth" {
		return false
	}
	if strings.ContainsAny(p.Auth.Prefix, "\r\n") {
		return false
	}
	for k, v := range p.Headers {
		if strings.ContainsAny(k+v, "\r\n") {
			return false
		}
	}
	for _, m := range p.Models {
		if m.ID == "" {
			return false
		}
	}
	return true
}
func (r *Registry) Get(id string) (Provider, bool) {
	if r == nil {
		return Provider{}, false
	}
	p, ok := r.providers[id]
	if ok {
		return p, true
	}
	for _, p := range r.providers {
		if p.Alias == id {
			return p, true
		}
	}
	return Provider{}, false
}
func (r *Registry) All() []Provider {
	out := []Provider{}
	if r != nil {
		for _, p := range r.providers {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (p Provider) Model(id string) (Model, bool) {
	for _, m := range p.Models {
		if m.ID == id {
			return m, true
		}
		for _, a := range m.Aliases {
			if a == id {
				return m, true
			}
		}
	}
	if p.PassthroughModels && id != "" {
		return Model{ID: id}, true
	}
	return Model{}, false
}
func Endpoint(base, path, suffix string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid provider endpoint")
	}
	if path != "" {
		p, e := url.Parse(path)
		if e != nil || p.IsAbs() || p.Host != "" || !strings.HasPrefix(p.Path, "/") {
			return "", errors.New("invalid provider path")
		}
		b := strings.TrimRight(u.Path, "/")
		tail := p.Path
		if !strings.HasSuffix(b, tail) {
			if strings.HasSuffix(b, "/v1") && strings.HasPrefix(tail, "/v1/") {
				tail = strings.TrimPrefix(tail, "/v1")
			}
			u.Path = b + tail
		}
		if p.RawQuery != "" {
			u.RawQuery = p.RawQuery
		}
	}
	if suffix != "" {
		q, e := url.ParseQuery(strings.TrimPrefix(suffix, "?"))
		if e != nil {
			return "", errors.New("invalid suffix")
		}
		v := u.Query()
		for k, x := range q {
			v[k] = x
		}
		u.RawQuery = v.Encode()
	}
	return u.String(), nil
}
