package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"zroute/gateway/internal/httpx"
)

type Options struct {
	Logger           *slog.Logger
	Version          string
	Health           func() bool
	Admin, Inference func(http.Handler) http.Handler
	Mount            func(chi.Router)
	Executor         http.Handler
	MCPStream        http.Handler
	MCPSSE           http.Handler
	MCPStatus        http.Handler
}

func New(o Options) http.Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Request-Id", httpx.ID())
			start := time.Now()
			rw := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				if recover() != nil {
					httpx.Error(rw, 500, "DEPENDENCY_UNAVAILABLE")
				}
				o.Logger.Info("http_request", "request_id", w.Header().Get("X-Request-Id"), "method", r.Method, "route", chi.RouteContext(r.Context()).RoutePattern(), "status", rw.Status(), "duration_ms", time.Since(start).Milliseconds())
			}()
			next.ServeHTTP(rw, r)
		})
	})
	r.Get("/api/health", func(w http.ResponseWriter, r *http.Request) {
		status := "degraded"
		if o.Health != nil && o.Health() {
			status = "ok"
		}
		httpx.JSON(w, 200, map[string]string{"status": status, "version": o.Version})
	})
	if o.MCPStream != nil {
		r.Handle("/api/mcp/stream", o.MCPStream)
	}
	if o.MCPSSE != nil {
		r.Get("/api/mcp/sse", o.MCPSSE.ServeHTTP)
	}
	if o.MCPStatus != nil {
		r.Get("/api/mcp/status", o.MCPStatus.ServeHTTP)
	}
	r.Group(func(r chi.Router) {
		if o.Admin != nil {
			r.Use(o.Admin)
		} else {
			r.Use(deny)
		}
		if o.Mount != nil {
			o.Mount(r)
		}
	})
	r.Route("/v1", func(r chi.Router) {
		if o.Inference != nil {
			r.Use(o.Inference)
		} else {
			r.Use(deny)
		}
		if o.Executor != nil {
			r.Handle("/*", o.Executor)
		} else {
			r.Handle("/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { httpx.Error(w, 503, "UPSTREAM_UNAVAILABLE") }))
		}
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpx.Error(w, 404, "NOT_FOUND") })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) { httpx.Error(w, 400, "INVALID_ARGUMENT") })
	return r
}
func deny(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { httpx.Error(w, 401, "UNAUTHORIZED") })
}
