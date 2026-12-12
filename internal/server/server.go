// Package server is rehearse's HTTP API and web UI host.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/agent/claude"
	"github.com/atger/rehearse/internal/agent/gemini"
	"github.com/atger/rehearse/internal/agent/openai"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/version"
	"github.com/atger/rehearse/internal/webui"
)

// Server holds the app's dependencies.
type Server struct {
	cfg   config.Config
	store *store.Store
	log   *slog.Logger
	http  *http.Client
}

// New returns a Server.
func New(cfg config.Config, st *store.Store, log *slog.Logger) *Server {
	return &Server{cfg: cfg, store: st, log: log, http: &http.Client{Timeout: 3 * time.Second}}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/models/test", s.testModel)
	mux.HandleFunc("GET /api/apps", s.listApps)
	mux.HandleFunc("POST /api/apps", s.createApp)
	mux.HandleFunc("GET /api/demos", s.listDemos)
	mux.HandleFunc("POST /api/demos", s.createDemo)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	mux.Handle("/", webui.Handler())

	var h http.Handler = mux
	h = s.requirePassword(h)
	h = s.logRequests(h)
	return h
}

// NewAgent builds the Agent for a resolved backend.
func NewAgent(b agent.Backend) (agent.Agent, error) {
	switch b.Kind {
	case agent.BackendOpenAI:
		return openai.New(b.BaseURL, b.APIKey(), b.Model), nil
	case agent.BackendAnthropic:
		return claude.New(b.APIKey(), b.Model), nil
	case agent.BackendGemini:
		return gemini.New(b.APIKey(), b.Model), nil
	}
	return nil, errors.New(b.Reason)
}

type statusResponse struct {
	Version string        `json:"version"`
	Planner agent.Backend `json:"planner"`
	Sandbox component     `json:"sandbox"`
	Store   component     `json:"store"`
}

type component struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	resp := statusResponse{
		Version: version.Version,
		Planner: agent.ResolvePlanner(s.cfg, nil),
		Sandbox: s.checkSandbox(r.Context()),
		Store:   component{OK: true},
	}
	if err := s.store.Ping(r.Context()); err != nil {
		resp.Store = component{OK: false, Detail: err.Error()}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) checkSandbox(ctx context.Context) component {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.SandboxURL+"/health", nil)
	if err != nil {
		return component{Detail: err.Error()}
	}
	res, err := s.http.Do(req)
	if err != nil {
		return component{Detail: "sandbox not reachable at " + s.cfg.SandboxURL}
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return component{Detail: "sandbox returned " + res.Status}
	}
	return component{OK: true}
}

func (s *Server) testModel(w http.ResponseWriter, r *http.Request) {
	b := agent.ResolvePlanner(s.cfg, nil)
	if !b.Configured() {
		writeError(w, http.StatusBadRequest, b.Reason)
		return
	}
	if b.Kind != agent.BackendOpenAI {
		writeError(w, http.StatusNotImplemented, fmt.Sprintf("testing %s connections is not implemented yet", b.Kind))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	start := time.Now()
	models, err := openai.New(b.BaseURL, b.APIKey(), b.Model).ListModels(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	found := b.Model == ""
	for _, m := range models {
		if m == b.Model {
			found = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":      models,
		"model_found": found,
		"latency_ms":  time.Since(start).Milliseconds(),
	})
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.store.ListApps(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apps)
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	var in store.App
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if u, err := url.Parse(in.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "url must be an http(s) URL")
		return
	}
	in.Kind = "web" // desktop apps arrive in v0.3
	app, err := s.store.CreateApp(r.Context(), in)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, app)
}

func (s *Server) listDemos(w http.ResponseWriter, r *http.Request) {
	demos, err := s.store.ListDemos(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, demos)
}

func (s *Server) createDemo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AppID int64  `json:"app_id"`
		Goal  string `json:"goal"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Goal = strings.TrimSpace(in.Goal)
	if in.Goal == "" {
		writeError(w, http.StatusBadRequest, "goal is required")
		return
	}
	demo, err := s.store.CreateDemo(r.Context(), in.AppID, in.Goal)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "app not found")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	// TODO(v0.1): hand the demo to the job queue to start the rehearsal.
	writeJSON(w, http.StatusCreated, demo)
}

// requirePassword enables HTTP basic auth when APP_PASSWORD is set.
func (s *Server) requirePassword(next http.Handler) http.Handler {
	if s.cfg.AppPassword == "" {
		return next
	}
	want := []byte(s.cfg.AppPassword)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		_, pass, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(pass), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="rehearse"`)
			writeError(w, http.StatusUnauthorized, "password required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	s.log.Error("internal error", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
