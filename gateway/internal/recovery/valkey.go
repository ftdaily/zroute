package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/valkey-io/valkey-go"
)

// ValkeyState must point at Valkey-State, never the disposable response cache.
// Readiness requires CONFIG GET permission to verify noeviction.
type ValkeyState struct{ Client valkey.Client }

func (s ValkeyState) Ready(ctx context.Context) bool {
	if s.Client == nil || ctx.Err() != nil {
		return false
	}
	config, err := s.Client.Do(ctx, s.Client.B().ConfigGet().Parameter("maxmemory-policy").Build()).AsStrMap()
	return err == nil && config["maxmemory-policy"] == "noeviction"
}

// The digest comparison and retention extension must be one atomic operation.
const putMetadata = `
local old = redis.call('GET', KEYS[1])
if old then
 local m = cjson.decode(old)
 if m.digest ~= ARGV[2] then return 0 end
 if redis.call('PEXPIRETIME', KEYS[1]) >= tonumber(ARGV[3]) then return 1 end
end
redis.call('SET', KEYS[1], ARGV[1], 'PXAT', ARGV[3])
return 1
`

func (s ValkeyState) Put(ctx context.Context, key string, m Metadata) error {
	if s.Client == nil {
		return ErrUnavailable
	}
	if !time.Now().Before(m.ExpiresAt) || time.Until(m.ExpiresAt) > MaxTTL {
		return ErrInvalid
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	// Round up: server-side expiry must not precede the metadata deadline.
	expires := strconv.FormatInt(m.ExpiresAt.UnixMilli()+1, 10)
	n, err := s.Client.Do(ctx, s.Client.B().Eval().Script(putMetadata).Numkeys(1).Key("zroute:state:recovery:"+key).Arg(string(raw), m.Digest, expires).Build()).ToInt64()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if n != 1 {
		return ErrCollision
	}
	return nil
}

func (s ValkeyState) Get(ctx context.Context, key string) (Metadata, error) {
	if s.Client == nil {
		return Metadata{}, ErrUnavailable
	}
	raw, err := s.Client.Do(ctx, s.Client.B().Get().Key("zroute:state:recovery:"+key).Build()).ToString()
	if valkey.IsValkeyNil(err) {
		return Metadata{}, ErrNotFound
	}
	if err != nil {
		return Metadata{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	var m Metadata
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return Metadata{}, ErrIntegrity
	}
	if !time.Now().Before(m.ExpiresAt) {
		return Metadata{}, ErrNotFound
	}
	return m, nil
}
