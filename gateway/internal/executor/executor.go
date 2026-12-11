package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/logs"
	"zroute/gateway/internal/quota"
	"zroute/gateway/internal/registry"
)

type ConnectionStore interface {
	Active(context.Context, string) ([]connections.Connection, error)
}
type Step struct{ Provider, Model string }
type Plan struct {
	ID    string
	Steps []Step
}
type Resolver interface {
	Resolve(context.Context, string) (Plan, error)
}

var ErrNoCombo = errors.New("combo not found")

type Observation struct {
	RequestID, KeyID, Requested, Resolved, ProviderID, ConnectionID, ComboID string
	Status                                                                   int
	Started                                                                  time.Time
	Latency                                                                  time.Duration
	Request, Response                                                        []byte
	Secrets                                                                  []string
	RequestHeaders, ResponseHeaders                                          http.Header
	TokensIn, TokensOut, TokensCached                                        int64
	UsageMeasured                                                            bool
	Stream                                                                   bool
	Truncated                                                                bool
	CompressionOutcome                                                       string
	CacheStatus                                                              string
}
type Executor struct {
	Registry                 *registry.Registry
	Connections              ConnectionStore
	Cipher                   *connections.Cipher
	Client                   *http.Client
	Combos                   Resolver
	Quota                    *quota.Tracker
	Compression              *compression.Dispatcher
	DefaultCompressionEngine string
	Observe                  func(Observation)
}

func (e *Executor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" && r.URL.Path == "/v1/models" {
		e.models(w, r)
		return
	}
	if r.Method != "POST" || (r.URL.Path != "/v1/chat/completions" && r.URL.Path != "/v1/messages" && r.URL.Path != "/v1/responses") {
		httpx.Error(w, 503, "UPSTREAM_UNAVAILABLE")
		return
	}
	e.execute(w, r)
}
func (e *Executor) models(w http.ResponseWriter, r *http.Request) {
	key, ok := auth.Principal(r.Context())
	if !ok {
		httpx.Error(w, 401, "UNAUTHORIZED")
		return
	}
	if e.Connections == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	cs, err := e.Connections.Active(r.Context(), "")
	if err != nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	active := map[string]bool{}
	for _, c := range cs {
		active[c.ProviderID] = true
	}
	data := []map[string]any{}
	seen := map[string]bool{}
	for _, p := range e.Registry.All() {
		if !active[p.ID] || (p.Archetype != "openai" && p.Archetype != "anthropic" && p.Archetype != "cc") {
			continue
		}
		for _, m := range p.Models {
			id := p.ID + "/" + m.ID
			if m.TargetFormat == "openai-responses" || !auth.Allowed(key, id) && !auth.Allowed(key, m.ID) || seen[id] {
				continue
			}
			seen[id] = true
			data = append(data, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": p.ID})
		}
	}
	sort.Slice(data, func(i, j int) bool { return data[i]["id"].(string) < data[j]["id"].(string) })
	httpx.JSON(w, 200, map[string]any{"object": "list", "data": data})
}
func (e *Executor) direct(model, format string) (Step, bool) {
	if prefix, id, ok := strings.Cut(model, "/"); ok {
		if p, exists := e.Registry.Get(prefix); exists {
			if _, valid := p.Model(id); valid {
				return Step{p.ID, id}, true
			}
		}
	}
	for _, p := range e.Registry.All() {
		if p.Format != format || p.Archetype == "cc" {
			continue
		}
		for _, m := range p.Models {
			if m.ID == model {
				return Step{p.ID, model}, true
			}
		}
	}
	return Step{}, false
}
func (e *Executor) execute(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	key, ok := auth.Principal(r.Context())
	if !ok {
		httpx.Error(w, 401, "UNAUTHORIZED")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil || httpx.ValidateJSON(raw) != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	snapshot := append([]byte(nil), raw...)
	var body map[string]json.RawMessage
	_ = json.Unmarshal(raw, &body)
	var model string
	var stream bool
	if json.Unmarshal(body["model"], &model) != nil {
		httpx.Error(w, 400, "INVALID_ARGUMENT")
		return
	}
	if v, exists := body["stream"]; exists {
		if bytes.Equal(v, []byte("null")) || json.Unmarshal(v, &stream) != nil {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	source := "openai"
	switch r.URL.Path {
	case "/v1/messages":
		source = "claude"
		var n int64
		if json.Unmarshal(body["max_tokens"], &n) != nil || n < 1 {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
		var messages []json.RawMessage
		if json.Unmarshal(body["messages"], &messages) != nil || len(messages) == 0 {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	case "/v1/responses":
		source = "openai-responses"
		if _, hasInput := body["input"]; !hasInput {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	default:
		var messages []json.RawMessage
		if json.Unmarshal(body["messages"], &messages) != nil || len(messages) == 0 {
			httpx.Error(w, 400, "INVALID_ARGUMENT")
			return
		}
	}
	plan := Plan{}
	if e.Combos != nil {
		plan, err = e.Combos.Resolve(r.Context(), model)
		if err != nil && !errors.Is(err, ErrNoCombo) {
			httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
			return
		}
	}
	if len(plan.Steps) == 0 {
		step, found := e.direct(model, source)
		if !found {
			httpx.Error(w, 404, "NOT_FOUND")
			return
		}
		plan.Steps = []Step{step}
	}
	obs := Observation{Started: started, RequestID: w.Header().Get("X-Request-Id"), KeyID: key.ID, Requested: model, ComboID: plan.ID, Request: snapshot, RequestHeaders: r.Header.Clone(), Status: 503, CompressionOutcome: "SKIPPED_POLICY", CacheStatus: "bypass"}
	defer func() {
		obs.Latency = time.Since(started)
		if e.Observe != nil {
			e.Observe(obs)
		}
	}()
	if e.Connections == nil || e.Cipher == nil {
		httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
		return
	}
	client := e.Client
	if client == nil {
		client = NewClient(false)
	}
	var lastBody []byte
	lastStatus := 0
	lastType := "application/json"
	session := strings.TrimSpace(r.Header.Get("X-ZRoute-Session-Id"))
	if session == "" {
		session = httpx.ID()
	}
	var compressionRef string
	for _, step := range plan.Steps {
		if !auth.Allowed(key, step.Model) && !auth.Allowed(key, step.Provider+"/"+step.Model) {
			obs.Status = 403
			httpx.Error(w, 403, "KEY_POLICY_DENIED")
			return
		}
		p, found := e.Registry.Get(step.Provider)
		if !found {
			continue
		}
		m, found := p.Model(step.Model)
		if !found {
			continue
		}
		cs, e2 := e.Connections.Active(r.Context(), p.ID)
		if e2 != nil {
			httpx.Error(w, 503, "DEPENDENCY_UNAVAILABLE")
			return
		}
		for _, c := range cs {
			if c.ProviderID != p.ID || c.Status != "active" || (c.ExpiresAt != nil && !c.ExpiresAt.After(time.Now())) {
				continue
			}
			target := p.Format
			if m.TargetFormat != "" {
				target = m.TargetFormat
			}
			if c.TargetFormat != "" {
				target = c.TargetFormat
			}
			if target != "openai" && target != "claude" && target != "openai-responses" {
				continue
			}
			payload, e2 := prepare(body, source, target, m.ID, stream, p)
			if e2 != nil {
				continue
			}
			engine := strings.TrimSpace(r.Header.Get("X-ZRoute-Compression-Engine"))
			if engine == "" {
				engine = e.DefaultCompressionEngine
			}
			if engine == "" {
				engine = "off"
			}
			if e.Compression != nil {
				profile := strings.TrimSpace(r.Header.Get("X-ZRoute-Compression-Profile"))
				res := e.Compression.Apply(r.Context(), compression.Request{Engine: engine, Profile: profile, Body: payload, Tenant: key.ID, Session: session})
				payload = res.Body
				obs.CompressionOutcome = res.Outcome
				compressionRef = res.Reference
			} else {
				obs.CompressionOutcome = "SKIPPED_POLICY"
				compressionRef = ""
			}
			obs.CacheStatus = "bypass"
			if p.Archetype == "cc" && target == "claude" {
				payload, e2 = ccBody(payload, p, session, c.ID)
				if e2 != nil {
					continue
				}
			}
			secret, e2 := e.Cipher.Decrypt(c.Encrypted, c.ID)
			if e2 != nil {
				continue
			}
			var creds connections.Credentials
			if json.Unmarshal(secret, &creds) != nil {
				continue
			}
			token := creds.APIKey
			if c.AuthType == "oauth" {
				token = creds.AccessToken
			}
			if token == "" {
				continue
			}
			obs.Secrets = append(obs.Secrets, token, creds.APIKey, creds.AccessToken, creds.RefreshToken)
			base := p.BaseURL
			if c.BaseURL != "" {
				base = c.BaseURL
			}
			path := p.ChatPath
			if target != p.Format {
				switch target {
				case "openai":
					path = "/chat/completions"
				case "claude":
					path = "/messages"
				case "openai-responses":
					path = "/responses"
				}
			}
			endpoint, e2 := registry.Endpoint(base, path, p.Suffix)
			if e2 != nil {
				continue
			}
			req, e2 := http.NewRequestWithContext(r.Context(), "POST", endpoint, bytes.NewReader(payload))
			if e2 != nil {
				continue
			}
			for k, v := range p.Headers {
				req.Header.Set(k, v)
			}
			req.Header.Set("Content-Type", "application/json")
			if target == "claude" {
				if req.Header.Get("anthropic-version") == "" && p.Archetype != "cc" {
					req.Header.Set("anthropic-version", "2023-06-01")
				}
				req.Header.Set("anthropic-beta", strings.Join(p.Beta.Static, ","))
			}
			req.Header.Set(p.Auth.Header, p.Auth.Prefix+token)
			if c.AuthType == "oauth" {
				req.Header.Del("x-api-key")
				req.Header.Set("Authorization", "Bearer "+token)
			}
			if p.Archetype == "cc" && target == "claude" {
				if ccHeaders(req, p, session) != nil {
					continue
				}
				req = req.WithContext(context.WithValue(req.Context(), orderKey{}, p.Identity.HeaderOrder))
			}
			obs.ProviderID, obs.ConnectionID, obs.Resolved = p.ID, c.ID, m.ID
			res, e2 := client.Do(req)
			if e2 != nil {
				if r.Context().Err() != nil {
					return
				}
				lastStatus = 502
				lastBody = nil
				continue
			}
			obs.ResponseHeaders = res.Header.Clone()
			if e.Quota != nil && hasQuota(res.Header) {
				_ = e.Quota.Observe(r.Context(), c.ID, p.ID, "daily", res.Header, quota.Usage{}, time.Now().UTC())
			}
			if res.StatusCode == 429 || res.StatusCode >= 500 {
				lastStatus = res.StatusCode
				lastType = res.Header.Get("Content-Type")
				lastBody, e2 = io.ReadAll(io.LimitReader(res.Body, 4<<20))
				res.Body.Close()
				if e2 != nil {
					lastBody = nil
				}
				continue
			}
			obs.Status = res.StatusCode
			if stream && res.StatusCode >= 200 && res.StatusCode < 300 {
				_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-cache")
				if obs.CompressionOutcome != "" {
					w.Header().Set("X-ZRoute-Compression-Outcome", obs.CompressionOutcome)
				}
				if compressionRef != "" {
					w.Header().Set("X-ZRoute-Recovery-Ref", compressionRef)
				}
				w.WriteHeader(res.StatusCode)
				capture := &boundedBuffer{}
				if target != source {
					st := newStreamTranslator(target, source, m.ID)
					if st == nil {
						res.Body.Close()
						return
					}
					scanner := bufio.NewScanner(res.Body)
					scanner.Buffer(make([]byte, 4096), 4<<20)
					writeFailed := false
					for scanner.Scan() {
						if r.Context().Err() != nil {
							break
						}
						frames, terr := st.ProcessLine(scanner.Bytes())
						if terr != nil {
							break
						}
						for _, frame := range frames {
							capture.Write(frame)
							if _, e2 = w.Write(frame); e2 != nil {
								writeFailed = true
								break
							}
						}
						if writeFailed {
							break
						}
						if f, yes := w.(http.Flusher); yes {
							f.Flush()
						}
					}
					if !writeFailed && r.Context().Err() == nil {
						if tail, terr := st.Flush(); terr == nil {
							for _, frame := range tail {
								capture.Write(frame)
								_, _ = w.Write(frame)
							}
							if f, yes := w.(http.Flusher); yes {
								f.Flush()
							}
						}
					}
					res.Body.Close()
					obs.Stream = true
					obs.Truncated = capture.Truncated
					obs.Response = capture.Bytes()
					usage(&obs, true)
					return
				}
				buf := make([]byte, 16<<10)
				for {
					n, readErr := res.Body.Read(buf)
					if n > 0 {
						capture.Write(buf[:n])
						if _, e2 = w.Write(buf[:n]); e2 != nil {
							break
						}
						if f, yes := w.(http.Flusher); yes {
							f.Flush()
						}
					}
					if readErr != nil {
						if readErr != io.EOF && r.Context().Err() == nil {
							event := "data: {\"error\":{\"code\":\"UPSTREAM_UNAVAILABLE\",\"message\":\"Upstream stream interrupted\"}}\n\n"
							if source == "claude" {
								event = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Upstream stream interrupted\"}}\n\n"
							}
							capture.Write([]byte(event))
							_, _ = io.WriteString(w, event)
							if f, ok := w.(http.Flusher); ok {
								f.Flush()
							}
						}
						break
					}
				}
				res.Body.Close()
				obs.Stream = true
				obs.Truncated = capture.Truncated
				obs.Response = capture.Bytes()
				usage(&obs, true)
				return
			}
			var response []byte
			if p.Archetype == "cc" && target == "claude" && p.Streaming.Force && res.StatusCode >= 200 && res.StatusCode < 300 {
				response, e2 = accumulateCC(res.Body)
			} else {
				response, e2 = io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
			}
			res.Body.Close()
			if e2 != nil || len(response) > 4<<20 {
				obs.Status = 502
				httpx.Error(w, 502, "UPSTREAM_UNAVAILABLE")
				return
			}
			if target != source && res.StatusCode < 300 {
				response, e2 = translateResponse(response, target, source)
				if e2 != nil {
					obs.Status = 502
					httpx.Error(w, 502, "UPSTREAM_UNAVAILABLE")
					return
				}
			}
			obs.Response = response
			if res.StatusCode >= 400 {
				response = safeError(response, obs.Secrets, w.Header().Get("X-Request-Id"))
				obs.Response = response
			}
			usage(&obs, false)
			if res.StatusCode >= 200 && res.StatusCode < 300 {
				if obs.CompressionOutcome != "" {
					w.Header().Set("X-ZRoute-Compression-Outcome", obs.CompressionOutcome)
				}
				if compressionRef != "" {
					w.Header().Set("X-ZRoute-Recovery-Ref", compressionRef)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(res.StatusCode)
			_, _ = w.Write(response)
			return
		}
	}
	if lastStatus != 0 {
		obs.Status = lastStatus
		obs.Response = lastBody
		if len(lastBody) > 0 {
			lastBody = safeError(lastBody, obs.Secrets, w.Header().Get("X-Request-Id"))
			obs.Response = lastBody
			lastType = "application/json"
			w.Header().Set("Content-Type", lastType)
			w.WriteHeader(lastStatus)
			_, _ = w.Write(lastBody)
			return
		}
	}
	if lastStatus != 0 {
		httpx.Error(w, lastStatus, "UPSTREAM_UNAVAILABLE")
		return
	}
	httpx.Error(w, 503, "UPSTREAM_UNAVAILABLE")
}
func safeError(raw []byte, secrets []string, id string) []byte {
	r, err := logs.Redact(logs.Record{ResponseBody: raw, Secrets: secrets})
	if err == nil && json.Valid(r.ResponseBody) && len(r.ResponseBody) > 0 {
		var envelope struct {
			Error struct {
				Code      string `json:"code"`
				Message   string `json:"message"`
				RequestID string `json:"requestId"`
			} `json:"error"`
		}
		if json.Unmarshal(r.ResponseBody, &envelope) == nil && envelope.Error.Code == "UPSTREAM_UNAVAILABLE" && envelope.Error.Message != "" && envelope.Error.RequestID != "" {
			return r.ResponseBody
		}
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": "UPSTREAM_UNAVAILABLE", "message": "Upstream request failed", "requestId": id}})
	return b
}
func hasQuota(h http.Header) bool {
	for k := range h {
		l := strings.ToLower(k)
		if strings.HasPrefix(l, "x-ratelimit-") || strings.HasPrefix(l, "anthropic-ratelimit-") {
			return true
		}
	}
	return false
}

type boundedBuffer struct {
	bytes.Buffer
	Truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len()+n <= 4<<20 {
		_, _ = b.Buffer.Write(p)
	} else {
		b.Truncated = true
	}
	return n, nil
}
func usage(o *Observation, sse bool) {
	parse := func(raw []byte) {
		var v struct {
			Usage   map[string]int64 `json:"usage"`
			Message struct {
				Usage map[string]int64 `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(raw, &v) != nil {
			return
		}
		for k, n := range v.Message.Usage {
			if v.Usage == nil {
				v.Usage = map[string]int64{}
			}
			v.Usage[k] = n
		}
		for k, n := range v.Usage {
			if k == "prompt_tokens" || k == "input_tokens" || k == "completion_tokens" || k == "output_tokens" {
				o.UsageMeasured = true
			}
			if n < 0 {
				continue
			}
			switch k {
			case "prompt_tokens", "input_tokens":
				o.TokensIn = n
			case "completion_tokens", "output_tokens":
				o.TokensOut = n
			case "cache_read_input_tokens":
				o.TokensCached = n
			}
		}
	}
	if sse {
		for _, line := range bytes.Split(o.Response, []byte("\n")) {
			if bytes.HasPrefix(line, []byte("data: ")) {
				parse(line[6:])
			}
		}
	} else {
		parse(o.Response)
	}
}
