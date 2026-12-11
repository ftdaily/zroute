package logs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"zroute/gateway/internal/httpx"
)

var (
	ErrFull    = errors.New("log queue full")
	ErrClosed  = errors.New("log writer closed")
	ErrInvalid = errors.New("invalid log record")
)

type Record struct {
	ID                    string          `json:"id"`
	CreatedAt             time.Time       `json:"createdAt"`
	RequestID             string          `json:"requestId"`
	APIKeyID              string          `json:"apiKeyId,omitempty"`
	ModelRequested        string          `json:"modelRequested,omitempty"`
	ModelResolved         string          `json:"modelResolved,omitempty"`
	ProviderID            string          `json:"providerId,omitempty"`
	ConnectionID          string          `json:"connectionId,omitempty"`
	ComboID               string          `json:"comboId,omitempty"`
	StatusCode            *int64          `json:"statusCode,omitempty"`
	LatencyMs             *int64          `json:"latencyMs,omitempty"`
	TTFTMs                *int64          `json:"ttftMs,omitempty"`
	TokensIn              *int64          `json:"tokensIn,omitempty"`
	TokensOut             *int64          `json:"tokensOut,omitempty"`
	CacheStatus           string          `json:"cacheStatus,omitempty"`
	CompressionOutcome    string          `json:"compressionOutcome,omitempty"`
	RequestBody           json.RawMessage `json:"requestBody,omitempty"`
	ResponseBody          json.RawMessage `json:"responseBody,omitempty"`
	Source                string          `json:"source"`
	TokensCached          *int64          `json:"-"`
	CompressionBytesSaved *int64          `json:"-"`
	CostMicros            int64           `json:"-"`
	ErrorCode             string          `json:"-"`
	RequestHeaders        http.Header     `json:"-"`
	ResponseHeaders       http.Header     `json:"-"`
	Secrets               []string        `json:"-"`
}

type Sink interface {
	WriteBatch(context.Context, []Record) error
}
type Config struct {
	Capacity, BatchSize, MaxRecordBytes int
	FlushInterval, WriteTimeout         time.Duration
}
type Writer struct {
	mu     sync.Mutex
	queue  chan Record
	done   chan struct{}
	closed bool
	err    error
	sink   Sink
	config Config
}

func NewWriter(sink Sink, c Config) *Writer {
	if c.Capacity <= 0 {
		c.Capacity = 256
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 32
	}
	if c.MaxRecordBytes <= 0 {
		c.MaxRecordBytes = 8 << 20
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 5 * time.Second
	}
	w := &Writer{queue: make(chan Record, c.Capacity), done: make(chan struct{}), sink: sink, config: c}
	go w.run()
	return w
}
func (w *Writer) Submit(ctx context.Context, r Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > w.config.MaxRecordBytes {
		return ErrInvalid
	}
	size := len(raw)
	for _, h := range []http.Header{r.RequestHeaders, r.ResponseHeaders} {
		for k, vs := range h {
			size += len(k)
			for _, v := range vs {
				size += len(v)
			}
		}
	}
	for _, s := range r.Secrets {
		size += len(s)
	}
	if size > w.config.MaxRecordBytes {
		return ErrInvalid
	}
	if r.ID == "" {
		r.ID = httpx.ID()
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	if err = validate(r); err != nil {
		return err
	}
	r, err = Redact(r)
	if err != nil {
		return err
	}
	// Clone caller-owned numeric pointers as well as bodies before asynchronous use.
	raw, _ = json.Marshal(r)
	var cloned Record
	if err = json.Unmarshal(raw, &cloned); err != nil {
		return ErrInvalid
	}
	cloned.TokensCached = clone(r.TokensCached)
	cloned.CompressionBytesSaved = clone(r.CompressionBytesSaved)
	cloned.CostMicros = r.CostMicros
	cloned.ErrorCode = r.ErrorCode
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	select {
	case w.queue <- cloned:
		return nil
	default:
		return ErrFull
	}
}
func clone(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func validate(r Record) error {
	if !httpx.UUID(r.ID) || !httpx.Text(r.RequestID, 1, 256) || r.CreatedAt.Year() < 1 || r.CreatedAt.Year() > 9999 {
		return ErrInvalid
	}
	for _, v := range []string{r.APIKeyID, r.ConnectionID, r.ComboID} {
		if v != "" && !httpx.UUID(v) {
			return ErrInvalid
		}
	}
	for _, v := range []*int64{r.LatencyMs, r.TTFTMs, r.TokensIn, r.TokensOut, r.TokensCached, r.CompressionBytesSaved} {
		if v != nil && *v < 0 {
			return ErrInvalid
		}
	}
	if r.StatusCode != nil && (*r.StatusCode < 100 || *r.StatusCode > 599) || r.CostMicros < 0 {
		return ErrInvalid
	}
	if r.CacheStatus != "" && r.CacheStatus != "hit_exact" && r.CacheStatus != "hit_semantic" && r.CacheStatus != "miss" && r.CacheStatus != "bypass" {
		return ErrInvalid
	}
	switch r.CompressionOutcome {
	case "", "APPLIED", "PASSTHROUGH_UNSUPPORTED", "PASSTHROUGH_ERROR", "SKIPPED_POLICY":
	default:
		return ErrInvalid
	}
	return nil
}
func (w *Writer) Close(ctx context.Context) error {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.mu.Unlock()
	select {
	case <-w.done:
		return w.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (w *Writer) run() {
	defer close(w.done)
	ticker := time.NewTicker(w.config.FlushInterval)
	defer ticker.Stop()
	batch := make([]Record, 0, w.config.BatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), w.config.WriteTimeout)
		var err error
		if w.sink == nil {
			err = errors.New("log sink unavailable")
		} else {
			err = w.sink.WriteBatch(ctx, batch)
		}
		cancel()
		if err != nil && w.err == nil {
			w.err = err
		}
		batch = make([]Record, 0, w.config.BatchSize)
	}
	for {
		select {
		case r, ok := <-w.queue:
			if !ok {
				flush()
				return
			}
			batch = append(batch, r)
			if len(batch) >= w.config.BatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

var bearer = regexp.MustCompile(`(?i)\bBearer\s+[^\s"'<>;,]+`)
var keyPattern = regexp.MustCompile(`\b(?:sk|rk|pk)-(?:[A-Za-z0-9_-]{6,})`)
var credentialURL = regexp.MustCompile(`(?i)https?://[^\s"'<>]+`)
var assignment = regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|password|secret|authorization|cookie)=)[^&\s"'<>]+`)

func sensitive(k string) bool {
	k = strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(k))
	return strings.Contains(k, "authorization") || strings.Contains(k, "cookie") || strings.Contains(k, "apikey") || strings.Contains(k, "secret") || strings.Contains(k, "password") || strings.HasSuffix(k, "token") || k == "credentials"
}

// Redact scrubs both bodies together, using sensitive values from either side and headers.
// Headers are redaction inputs only: the frozen CallLog schema has no header fields.
func Redact(r Record) (Record, error) {
	secrets := append([]string(nil), r.Secrets...)
	var bodies [2]map[string]any
	for i, raw := range []json.RawMessage{r.RequestBody, r.ResponseBody} {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if httpx.ValidateJSON(raw) != nil {
			return Record{}, ErrInvalid
		}
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.UseNumber()
		if d.Decode(&bodies[i]) != nil {
			return Record{}, ErrInvalid
		}
	}
	var collect func(any)
	collect = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, v := range x {
				if sensitive(k) {
					var values func(any)
					values = func(v any) {
						switch a := v.(type) {
						case string:
							if a != "" {
								secrets = append(secrets, a)
								if strings.HasPrefix(strings.ToLower(a), "bearer ") {
									secrets = append(secrets, strings.TrimSpace(a[7:]))
								}
							}
						case []any:
							for _, e := range a {
								values(e)
							}
						case map[string]any:
							for _, e := range a {
								values(e)
							}
						}
					}
					values(v)
				}
				collect(v)
			}
		case []any:
			for _, e := range x {
				collect(e)
			}
		case string:
			for _, token := range bearer.FindAllString(x, -1) {
				fields := strings.Fields(token)
				if len(fields) == 2 {
					secrets = append(secrets, fields[1])
				}
			}
			secrets = append(secrets, keyPattern.FindAllString(x, -1)...)
			for _, pair := range assignment.FindAllString(x, -1) {
				if i := strings.IndexByte(pair, '='); i >= 0 && i+1 < len(pair) {
					secrets = append(secrets, pair[i+1:])
					if decoded, e := url.QueryUnescape(pair[i+1:]); e == nil {
						secrets = append(secrets, decoded)
					}
				}
			}
			for _, raw := range credentialURL.FindAllString(x, -1) {
				u, e := url.Parse(raw)
				if e == nil && u.User != nil {
					secrets = append(secrets, u.User.String())
					if p, ok := u.User.Password(); ok && p != "" {
						secrets = append(secrets, p, url.PathEscape(p))
					}
				}
			}
		}
	}
	for _, b := range bodies {
		collect(b)
	}
	for _, h := range []http.Header{r.RequestHeaders, r.ResponseHeaders} {
		for k, vs := range h {
			if sensitive(k) {
				for _, v := range vs {
					if v != "" {
						secrets = append(secrets, v)
						if strings.HasPrefix(strings.ToLower(v), "bearer ") {
							secrets = append(secrets, strings.TrimSpace(v[7:]))
						}
					}
				}
			}
		}
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	scrub := func(s string) string {
		for _, secret := range secrets {
			if secret != "" {
				s = strings.ReplaceAll(s, secret, "[REDACTED]")
			}
		}
		s = bearer.ReplaceAllString(s, "Bearer [REDACTED]")
		s = keyPattern.ReplaceAllString(s, "[REDACTED]")
		return assignment.ReplaceAllString(s, "${1}[REDACTED]")
	}
	var clean func(any) any
	clean = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, v := range x {
				if !sensitive(k) {
					out[scrub(k)] = clean(v)
				}
			}
			return out
		case []any:
			for i, v := range x {
				x[i] = clean(v)
			}
			return x
		case string:
			return scrub(x)
		default:
			return v
		}
	}
	for i, b := range bodies {
		if b == nil {
			continue
		}
		raw, err := json.Marshal(clean(b))
		if err != nil {
			return Record{}, err
		}
		if i == 0 {
			r.RequestBody = raw
		} else {
			r.ResponseBody = raw
		}
	}
	r.RequestID = scrub(r.RequestID)
	r.ModelRequested = scrub(r.ModelRequested)
	r.ModelResolved = scrub(r.ModelResolved)
	r.ProviderID = scrub(r.ProviderID)
	r.ErrorCode = scrub(r.ErrorCode)
	r.RequestHeaders = nil
	r.ResponseHeaders = nil
	r.Secrets = nil
	r.Source = "postgres"
	return r, nil
}
