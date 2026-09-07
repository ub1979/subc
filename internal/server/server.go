// Package server wires the configured providers to the API surfaces and
// applies the cross-cutting middleware.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/idrak/subc/internal/api/anthropicapi"
	"github.com/idrak/subc/internal/api/authapi"
	"github.com/idrak/subc/internal/api/ollamaapi"
	"github.com/idrak/subc/internal/api/openaiapi"
	"github.com/idrak/subc/internal/config"
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/credstore"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/provider/anthropic"
	"github.com/idrak/subc/internal/provider/codex"
	"github.com/idrak/subc/internal/provider/mock"
	"github.com/idrak/subc/internal/provider/subproc"
)

// Build constructs the registry described by cfg.
func Build(cfg *config.Config, logger *log.Logger) (*provider.Registry, error) {
	reg := provider.NewRegistry()

	for _, pc := range cfg.Providers {
		if !pc.IsEnabled() {
			continue
		}
		var p provider.Provider

		models := make([]core.Model, 0, len(pc.Models))
		for _, m := range pc.Models {
			models = append(models, m.ToCore())
		}

		switch pc.Type {
		case "codex", "openai":
			p = codex.New(codex.Options{
				BackendURL:      pc.BaseURL,
				Models:          models,
				Instructions:    pc.Instructions,
				AuthPath:        pc.CredPath,
				CredentialsPath: cfg.CredentialsPath,
				APIKey:          pc.APIKey,
				Debug:           cfg.Debug,
			})
		case "anthropic", "claude":
			p = anthropic.New(anthropic.Options{
				BaseURL:         pc.BaseURL,
				Models:          models,
				CredPath:        pc.CredPath,
				CredentialsPath: cfg.CredentialsPath,
				APIKey:          pc.APIKey,
				Debug:           cfg.Debug,
			})
		case "subprocess":
			p = subproc.New(subproc.Options{
				ProviderName: pc.Name,
				Command:      pc.Command,
				Args:         pc.Args,
				Env:          pc.Env,
				WorkDir:      pc.WorkDir,
				Models:       models,
				Timeout:      pc.Timeout.Std(),
				StripANSI:    pc.StripANSI,
				Debug:        cfg.Debug,
			})
		case "mock":
			p = mock.New()
		default:
			return nil, fmt.Errorf("unknown provider type %q", pc.Type)
		}

		reg.Register(p)
		logger.Printf("provider %-8s ready", p.Name())
	}

	for from, to := range cfg.Aliases {
		reg.Alias(from, to)
	}
	return reg, nil
}

// Router builds the HTTP handler with all three surfaces mounted.
func Router(cfg *config.Config, reg *provider.Registry, logger *log.Logger) http.Handler {
	mux := http.NewServeMux()

	(&openaiapi.Handler{Registry: reg, Logger: logger}).Register(mux)
	(&anthropicapi.Handler{Registry: reg, Logger: logger}).Register(mux)
	(&ollamaapi.Handler{Registry: reg, Logger: logger}).Register(mux)

	authapi.CredentialsPath = credstore.SubcStorePath(cfg.CredentialsPath)
	(&authapi.Handler{Registry: reg, Logger: logger}).Register(mux)

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		health(w, r, reg)
	})
	// Ollama clients probe the root to decide whether a server is present.
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "Ollama is running")
	})

	var h http.Handler = mux
	h = withAuth(cfg.APIKey, h)
	h = withCORS(cfg.AllowedOrigins, h)
	h = withTimeout(cfg.RequestTimeout.Std(), h)
	h = withLogging(logger, h)
	h = withRecovery(logger, h)
	return h
}

func health(w http.ResponseWriter, r *http.Request, reg *provider.Registry) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	providers := []map[string]any{}
	healthy := 0
	for _, p := range reg.Providers() {
		entry := map[string]any{"name": p.Name(), "ok": true}
		if err := p.Health(ctx); err != nil {
			entry["ok"] = false
			entry["error"] = err.Error()
		} else {
			healthy++
		}
		providers = append(providers, entry)
	}

	// The status describes the providers; the HTTP code describes the server.
	// Signing in happens *after* the server starts, so "nothing signed in yet"
	// is a normal state, not an outage — a start script probing this endpoint
	// must be able to tell "up but idle" from "failed to start".
	state := "ok"
	switch {
	case len(providers) == 0:
		state = "no_providers"
	case healthy == 0:
		state = "no_credentials"
	case healthy < len(providers):
		state = "degraded"
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":    state,
		"ready":     healthy,
		"total":     len(providers),
		"providers": providers,
	})
}

// ---- middleware ----

// withAuth enforces a bearer key when one is configured. The comparison is a
// plain one: this is a loopback service and the key exists to stop other local
// processes and web pages, not to resist an attacker who can time requests.
func withAuth(key string, next http.Handler) http.Handler {
	if key == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if got == "" {
			got = r.Header.Get("x-api-key")
		}
		if got == "" {
			// The sign-in page is opened in a browser, which cannot set a
			// header, so the key may also be given in the query string.
			got = r.URL.Query().Get("key")
		}
		if got != key {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"message": "missing or invalid API key",
					"type":    "authentication_error",
				},
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withCORS(origins []string, next http.Handler) http.Handler {
	if len(origins) == 0 {
		return next
	}
	allowAll := false
	allowed := map[string]bool{}
	for _, o := range origins {
		if o == "*" {
			allowAll = true
		}
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (allowAll || allowed[origin]) {
			if allowAll {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Add("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version, anthropic-beta")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Max-Age", "86400")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withTimeout bounds a request. It uses the request context rather than
// http.TimeoutHandler, which buffers the whole response and would defeat
// streaming entirely.
func withTimeout(d time.Duration, next http.Handler) http.Handler {
	if d <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wrote {
		s.status, s.wrote = http.StatusOK, true
	}
	return s.ResponseWriter.Write(b)
}

// Flush must be forwarded or streaming stops working the moment logging is on.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func withLogging(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" || r.URL.Path == "/" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
	})
}

func withRecovery(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				// The response may already be streaming, in which case there is
				// nothing left to say; WriteHeader on a written response is a
				// no-op with a log line, which is acceptable here.
				w.WriteHeader(http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
