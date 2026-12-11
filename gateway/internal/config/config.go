package config

import (
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
)

type Config struct {
	ListenAddr, AdminToken, PostgresDSN, ValkeyCacheAddr, ValkeyStateAddr, DataplaneSocket, RegistryDir string
	EncryptionKey                                                                                       []byte
	LogLevel                                                                                            slog.Level
 AllowLocalUpstream bool
}

func Load(get func(string) string) (Config, error) {
	c := Config{ListenAddr: get("ZROUTE_LISTEN_ADDR"), AdminToken: get("ZROUTE_ADMIN_TOKEN"), PostgresDSN: get("ZROUTE_POSTGRES_DSN"), ValkeyCacheAddr: get("ZROUTE_VALKEY_CACHE_ADDR"), ValkeyStateAddr: get("ZROUTE_VALKEY_STATE_ADDR"), DataplaneSocket: get("ZROUTE_DATAPLANE_SOCKET"), RegistryDir: get("ZROUTE_REGISTRY_DIR")}
	if c.ListenAddr == "" {
		c.ListenAddr = "127.0.0.1:20130"
	}
	if _, _, err := net.SplitHostPort(c.ListenAddr); err != nil {
		return c, errors.New("invalid ZROUTE_LISTEN_ADDR")
	}
	if raw := get("ZROUTE_ENCRYPTION_KEY"); raw != "" {
		var err error
		c.EncryptionKey, err = hex.DecodeString(raw)
		if err != nil || len(c.EncryptionKey) != 32 {
			return c, errors.New("ZROUTE_ENCRYPTION_KEY must be 32-byte hex")
		}
	}
	if raw := get("ZROUTE_LOG_LEVEL"); raw != "" {
		if err := c.LogLevel.UnmarshalText([]byte(strings.ToUpper(raw))); err != nil {
			return c, errors.New("invalid ZROUTE_LOG_LEVEL")
		}
	}
	if c.DataplaneSocket != "" && !filepath.IsAbs(c.DataplaneSocket) {
		return c, errors.New("ZROUTE_DATAPLANE_SOCKET must be absolute")
	}
	switch get("ZROUTE_ALLOW_LOCAL_UPSTREAM") {
	case "", "false":
		c.AllowLocalUpstream = false
	case "true":
		c.AllowLocalUpstream = true
	default:
		return c, errors.New("invalid ZROUTE_ALLOW_LOCAL_UPSTREAM")
	}
	return c, nil
}

func (c Config) Summary() map[string]any {
	return map[string]any{"listen": c.ListenAddr, "admin_configured": c.AdminToken != "", "encryption_configured": len(c.EncryptionKey) == 32, "postgres_configured": c.PostgresDSN != "", "valkey_cache_configured": c.ValkeyCacheAddr != "", "valkey_state_configured": c.ValkeyStateAddr != "", "dataplane_configured": c.DataplaneSocket != "", "registry_configured": c.RegistryDir != "", "allow_local_upstream": c.AllowLocalUpstream, "log_level": c.LogLevel.String()}
}

// LogValue prevents accidental structured logging of secret fields.
func (c Config) LogValue() slog.Value { return slog.AnyValue(c.Summary()) }
