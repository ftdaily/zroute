package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/valkey-io/valkey-go"
	"zroute/gateway/internal/analytics"
	"zroute/gateway/internal/api"
	"zroute/gateway/internal/archive"
	"zroute/gateway/internal/auth"
	"zroute/gateway/internal/combo"
	"zroute/gateway/internal/compression"
	"zroute/gateway/internal/config"
	"zroute/gateway/internal/connections"
	"zroute/gateway/internal/dataplane"
	dataplanev1 "zroute/gateway/internal/dataplane/dataplanev1"
	"zroute/gateway/internal/events"
	"zroute/gateway/internal/executor"
	"zroute/gateway/internal/httpx"
	"zroute/gateway/internal/logs"
	"zroute/gateway/internal/mcp"
	"zroute/gateway/internal/quota"
	"zroute/gateway/internal/recovery"
	"zroute/gateway/internal/registry"
)

const version = "0.1.0"

func main() {
	if err := runArgs(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		slog.Error("gateway_stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func runArgs(args []string, getenv func(string) string, out io.Writer) error {
	fs := flag.NewFlagSet("zroute", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	doMigrate := fs.Bool("migrate", false, "run database migrations and exit")
	doHealthcheck := fs.Bool("healthcheck", false, "check local HTTP /api/health and exit")
	doDataplaneCheck := fs.Bool("dataplane-check", false, "check dataplane UDS handshake and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *doMigrate {
		return runMigrate(getenv, out)
	}
	if *doHealthcheck {
		return runHealthcheck(getenv)
	}
	if *doDataplaneCheck {
		return runDataplaneCheck(getenv)
	}
	return run()
}

func runMigrate(getenv func(string) string, out io.Writer) error {
	dsn := strings.TrimSpace(getenv("ZROUTE_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("ZROUTE_POSTGRES_DSN is required for --migrate")
	}
	dir := strings.TrimSpace(getenv("ZROUTE_MIGRATIONS_DIR"))
	if dir == "" {
		dir = "../db/migrations"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open postgres for migration: %w", err)
	}
	defer db.Close()
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err := goose.Up(db, dir); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	_, _ = fmt.Fprintln(out, `{"migrated":true}`)
	return nil
}

func normalizeHealthAddr(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		return "127.0.0.1:20130"
	}
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func runHealthcheck(getenv func(string) string) error {
	target := normalizeHealthAddr(getenv("ZROUTE_LISTEN_ADDR"))
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + target + "/api/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck returned status %d", resp.StatusCode)
	}
	return nil
}

func runDataplaneCheck(getenv func(string) string) error {
	sock := strings.TrimSpace(getenv("ZROUTE_DATAPLANE_SOCKET"))
	if sock == "" {
		return errors.New("ZROUTE_DATAPLANE_SOCKET is required for --dataplane-check")
	}
	dp, err := dataplane.New(sock, 3, time.Second)
	if err != nil {
		return err
	}
	defer dp.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := dp.Handshake(ctx, &dataplanev1.HandshakeRequest{
		Meta: &dataplanev1.RequestMeta{RequestId: httpx.ID()},
	})
	if err != nil {
		return err
	}
	if resp.ContractMajor != 1 {
		return fmt.Errorf("dataplane contract major %d != 1", resp.ContractMajor)
	}
	return nil
}
func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("configuration", "config", cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var pool *pgxpool.Pool
	var keyStore auth.KeyStore
	var keyLookup auth.Store
	var connStore connections.Store
	var quotaStore quota.Store
	var activeStore executor.ConnectionStore
	var comboStore combo.Store
	if cfg.PostgresDSN != "" {
		pc, e := pgxpool.ParseConfig(cfg.PostgresDSN)
		if e != nil {
			return errors.New("invalid PostgreSQL configuration")
		}
		pc.ConnConfig.ConnectTimeout = 2 * time.Second
		pool, e = pgxpool.NewWithConfig(ctx, pc)
		if e != nil {
			return errors.New("PostgreSQL initialization failed")
		}
		defer pool.Close()
		pg := auth.PGStore{Pool: pool}
		keyStore, keyLookup = pg, pg
		connStore = connections.PGStore{Pool: pool}
		quotaStore = quota.PGStore{Pool: pool}
		activeStore = connections.PGStore{Pool: pool}
		comboStore = combo.PGStore{Pool: pool}
	}
	var clients []valkey.Client
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	connect := func(addr, component string) valkey.Client {
		if addr == "" {
			log.Info("dependency_health", "component", component, "status", "disabled")
			return nil
		}
		c, e := valkey.NewClient(valkey.ClientOption{InitAddress: []string{addr}, DisableCache: true, Dialer: net.Dialer{Timeout: 200 * time.Millisecond}, ConnWriteTimeout: 200 * time.Millisecond})
		if e != nil {
			log.Warn("dependency_health", "component", component, "status", "degraded")
			return nil
		}
		clients = append(clients, c)
		return c
	}
	cache := connect(cfg.ValkeyCacheAddr, "valkey_cache")
	stateClient := connect(cfg.ValkeyStateAddr, "valkey_state")
	var state auth.State
	if cfg.ValkeyStateAddr != "" {
		state = auth.ValkeyState{Client: stateClient}
	}
	dp, err := dataplane.New(cfg.DataplaneSocket, 3, time.Second)
	if err != nil {
		return errors.New("invalid dataplane configuration")
	}
	defer dp.Close()
	var box *connections.Cipher
	if len(cfg.EncryptionKey) > 0 {
		box, err = connections.NewCipher(cfg.EncryptionKey)
		if err != nil {
			return errors.New("encryption initialization failed")
		}
	}
	health := func() bool {
		ok := true
		check := func(component string, enabled bool, probe func(context.Context) error) {
			status := "disabled"
			if enabled {
				pctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
				e := probe(pctx)
				cancel()
				status = "healthy"
				if e != nil {
					status = "degraded"
				}
			}
			if status != "healthy" {
				ok = false
			}
			log.Info("dependency_health", "component", component, "status", status)
		}
		check("postgres", pool != nil, func(c context.Context) error { return pool.Ping(c) })
		check("valkey_cache", cache != nil, func(c context.Context) error { return cache.Do(c, cache.B().Ping().Build()).Error() })
		check("valkey_state", stateClient != nil, func(c context.Context) error { return stateClient.Do(c, stateClient.B().Ping().Build()).Error() })
		check("dataplane", cfg.DataplaneSocket != "", func(c context.Context) error {
			resp, e := dp.Handshake(c, &dataplanev1.HandshakeRequest{Meta: &dataplanev1.RequestMeta{RequestId: httpx.ID()}})
			if e != nil {
				return e
			}
			if resp.ContractMajor != 1 {
				return errors.New("dataplane contract mismatch")
			}
			return nil
		})
		return ok
	}
	reg, err := registry.Load(cfg.RegistryDir)
	if err != nil {
		return err
	}
	var writer *logs.Writer
	if pool != nil {
		writer = logs.NewWriter(logs.PGStore{Pool: pool}, logs.Config{})
		defer func() {
			drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := writer.Close(drain); err != nil {
				log.Error("log_drain_failed")
			}
		}()
	}
	exec := &executor.Executor{Registry: reg, Connections: activeStore, Cipher: box, Client: executor.NewClient(cfg.AllowLocalUpstream), Quota: &quota.Tracker{Store: quotaStore}, Compression: &compression.Dispatcher{Dataplane: dp}}
	if comboStore != nil {
		exec.Combos = combo.Resolver{Store: comboStore}
	}
	if writer != nil {
		exec.Observe = func(o executor.Observation) {
			status, latency := int64(o.Status), o.Latency.Milliseconds()
			cacheStatus := o.CacheStatus
			if cacheStatus == "" {
				cacheStatus = "bypass"
			}
			compressionOutcome := o.CompressionOutcome
			if compressionOutcome == "" {
				compressionOutcome = "SKIPPED_POLICY"
			}
			record := logs.Record{CreatedAt: o.Started, RequestID: o.RequestID, APIKeyID: o.KeyID, ModelRequested: o.Requested, ModelResolved: o.Resolved, ProviderID: o.ProviderID, ConnectionID: o.ConnectionID, ComboID: o.ComboID, StatusCode: &status, LatencyMs: &latency, TokensIn: &o.TokensIn, TokensOut: &o.TokensOut, TokensCached: &o.TokensCached, RequestBody: o.Request, Secrets: o.Secrets, RequestHeaders: o.RequestHeaders, ResponseHeaders: o.ResponseHeaders, CacheStatus: cacheStatus, CompressionOutcome: compressionOutcome}
			if !o.UsageMeasured {
				record.TokensIn = nil
				record.TokensOut = nil
				record.TokensCached = nil
			}
			if o.Stream {
				record.ResponseBody, _ = json.Marshal(map[string]any{"sse": string(o.Response), "truncated": o.Truncated})
			}
			if json.Valid(o.Response) && len(o.Response) > 0 && o.Response[0] == '{' {
				record.ResponseBody = o.Response
			}
			if err := writer.Submit(context.Background(), record); err != nil {
				log.Warn("log_enqueue_failed", "request_id", o.RequestID)
			}
		}
	}
	var archiveStore logs.ArchiveReader
	var recStore *recovery.Store
	s3Cfg := archive.S3ConfigFromEnv(os.Getenv)
	if s3Cfg.Endpoint != "" && s3Cfg.Bucket != "" {
		s3s, s3Err := archive.NewS3Store(ctx, s3Cfg)
		if s3Err != nil {
			log.Warn("s3_archive_init_failed", "reason", s3Err.Error())
		} else {
			archiveStore = s3s
		}
		if stateClient != nil {
			s3Rec, recErr := recovery.NewS3Artifacts(ctx, s3Cfg.Endpoint, s3Cfg.Region, s3Cfg.Bucket, s3Cfg.AccessKey, s3Cfg.SecretKey)
			if recErr != nil {
				log.Warn("s3_recovery_init_failed", "reason", recErr.Error())
			} else {
				recStore = &recovery.Store{
					Artifacts: s3Rec,
					State:     recovery.ValkeyState{Client: stateClient},
					TTL:       24 * time.Hour,
				}
				exec.Compression.Recovery = recStore
			}
		}
	}
	var logsStore logs.Store
	var analyticsStore analytics.Store
	if pool != nil {
		logsStore = logs.PGStore{Pool: pool, Archive: archiveStore}
		analyticsStore = analytics.PGStore{Pool: pool}
	}
	var cacheBackend mcp.CacheBackend
	if cache != nil {
		cacheBackend = mcp.ValkeyCacheBackend{Client: cache}
	}
	mcpSrv, err := mcp.New(mcp.Options{
		Version:     version,
		Logger:      log,
		Auth:        auth.Service{Store: keyLookup, State: state},
		Health:      health,
		Executor:    exec,
		Registry:    reg,
		Combos:      comboStore,
		Quota:       quotaStore,
		Connections: connStore,
		Logs:        logsStore,
		Analytics:   analyticsStore,
		Cache:       cacheBackend,
		Compression: exec.Compression,
		Recovery:    recStore,
	})
	if err != nil {
		return err
	}
	if cfg.DataplaneSocket != "" {
		dpReady := false
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			hctx, hcancel := context.WithTimeout(ctx, 200*time.Millisecond)
			resp, herr := dp.Handshake(hctx, &dataplanev1.HandshakeRequest{
				Meta: &dataplanev1.RequestMeta{RequestId: httpx.ID()},
			})
			hcancel()
			if herr == nil && resp.ContractMajor == 1 {
				dpReady = true
				break
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(200 * time.Millisecond):
			}
		}
		if dpReady {
			log.Info("dataplane_ready", "socket", cfg.DataplaneSocket)
		} else {
			log.Warn("dataplane_startup_degraded", "socket", cfg.DataplaneSocket)
		}
	}
	handler := api.New(api.Options{Executor: exec, Logger: log, Version: version, Health: health, Admin: auth.Admin(cfg.AdminToken), Inference: auth.Service{Store: keyLookup, State: state}.Middleware, MCPStream: mcpSrv.StreamHandler(), MCPSSE: mcpSrv.SSEHandler(), MCPStatus: mcpSrv.StatusHandler(), Mount: func(r chi.Router) {
		auth.Handler{Store: keyStore, State: state}.Routes(r)
		connections.Handler{Store: connStore, Cipher: box}.Routes(r)
		quota.Tracker{Store: quotaStore}.Routes(r)
		combo.Handler{Store: comboStore}.Routes(r)
		logs.Handler{Store: logs.PGStore{Pool: pool, Archive: archiveStore}}.Routes(r)
		analytics.Handler{Store: analytics.PGStore{Pool: pool}}.Routes(r)
		events.Handler{}.Routes(r)
	}})
	server := &http.Server{Addr: cfg.ListenAddr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10, BaseContext: func(net.Listener) context.Context { return ctx }}
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return errors.New("HTTP listen failed")
	}
	log.Info("http_listening", "address", listener.Addr().String())
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return errors.New("HTTP server failed")
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err = server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return errors.New("HTTP shutdown deadline exceeded")
		}
		<-done
		log.Info("shutdown_complete")
		return nil
	}
}
