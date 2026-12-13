// Package server is rehearse's HTTP API and web UI host.
package server

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/jobs"
	"github.com/atger/rehearse/internal/models"
	"github.com/atger/rehearse/internal/settings"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/storyboard"
	"github.com/atger/rehearse/internal/tts"
	"github.com/atger/rehearse/internal/version"
	"github.com/atger/rehearse/internal/webui"
)

// Waker is told when a demo is queued (the job worker).
type Waker interface{ Wake() }

// Server holds the app's dependencies.
type Server struct {
	cfg      config.Config
	store    *store.Store
	settings *settings.Manager
	worker   Waker
	log      *slog.Logger
	http     *http.Client
	// asker returns the chat model; tests replace it.
	asker func(ctx context.Context) (agent.Asker, error)
}

// New returns a Server. worker may be nil (tests).
func New(cfg config.Config, st *store.Store, set *settings.Manager, worker Waker, log *slog.Logger) *Server {
	s := &Server{cfg: cfg, store: st, settings: set, worker: worker, log: log, http: &http.Client{Timeout: 3 * time.Second}}
	s.asker = func(ctx context.Context) (agent.Asker, error) { return models.NewAsker(set.Planner(ctx)) }
	return s
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/status", s.status)

	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings/planner", s.putConnection(s.settings.SetPlanner))
	mux.HandleFunc("DELETE /api/settings/planner", s.deleteConnection(s.settings.SetPlanner))
	mux.HandleFunc("PUT /api/settings/speech", s.putConnection(s.settings.SetSpeech))
	mux.HandleFunc("DELETE /api/settings/speech", s.deleteConnection(s.settings.SetSpeech))
	mux.HandleFunc("POST /api/models/test", s.testModel)
	mux.HandleFunc("POST /api/speech/test", s.testSpeech)
	mux.HandleFunc("GET /api/speech/voices", s.speechVoices)

	mux.HandleFunc("GET /api/apps", s.listApps)
	mux.HandleFunc("POST /api/apps", s.createApp)
	mux.HandleFunc("PUT /api/apps/{id}", s.updateApp)
	mux.HandleFunc("DELETE /api/apps/{id}", s.deleteApp)

	mux.HandleFunc("POST /api/start", s.start)
	mux.HandleFunc("GET /api/demos/{id}/messages", s.listMessages)
	mux.HandleFunc("POST /api/demos/{id}/messages", s.postMessage)

	mux.HandleFunc("GET /api/demos", s.listDemos)
	mux.HandleFunc("POST /api/demos", s.createDemo)
	mux.HandleFunc("POST /api/demos/import", s.importDemo)
	mux.HandleFunc("GET /api/demos/{id}", s.getDemo)
	mux.HandleFunc("DELETE /api/demos/{id}", s.deleteDemo)
	mux.HandleFunc("GET /api/demos/{id}/storyboard", s.getStoryboard)
	mux.HandleFunc("PUT /api/demos/{id}/storyboard", s.putStoryboard)
	mux.HandleFunc("GET /api/demos/{id}/storyboard.yaml", s.downloadStoryboard)
	mux.HandleFunc("POST /api/demos/{id}/approve", s.transition(store.StatusRecordQueued,
		store.StatusNeedsReview, store.StatusReady, store.StatusFailed))
	mux.HandleFunc("POST /api/demos/{id}/render", s.transition(store.StatusRenderQueued, store.StatusReady))
	mux.HandleFunc("POST /api/demos/{id}/rehearse", s.transition(store.StatusQueued,
		store.StatusNeedsReview, store.StatusReady, store.StatusFailed))
	mux.HandleFunc("GET /api/demos/{id}/shots/{n}", s.getShot)
	mux.HandleFunc("GET /api/demos/{id}/video", s.getVideo)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	mux.Handle("/", webui.Handler())

	var h http.Handler = mux
	h = s.requirePassword(h)
	h = s.logRequests(h)
	return h
}

type statusResponse struct {
	Version string        `json:"version"`
	Planner agent.Backend `json:"planner"`
	Speech  bool          `json:"speech"`
	// SpeechProvider is "gemini" or "openai" when narration is on.
	SpeechProvider string    `json:"speech_provider,omitempty"`
	Sandbox        component `json:"sandbox"`
	// WindowsSandbox is set only when WINDOWS_SANDBOX_URL is configured.
	WindowsSandbox *component `json:"windows_sandbox,omitempty"`
	Store          component  `json:"store"`
	LiveViewURL    string     `json:"live_view_url"`
}

type component struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	resp := statusResponse{
		Version:     version.Version,
		Planner:     s.settings.Planner(r.Context()),
		Speech:      s.settings.Speech(r.Context()) != nil,
		Sandbox:     s.checkSandbox(r.Context(), s.cfg.SandboxURL),
		Store:       component{OK: true},
		LiveViewURL: s.cfg.LiveViewURL,
	}
	if sp := s.settings.Speech(r.Context()); sp != nil {
		resp.SpeechProvider = string(sp.Provider)
	}
	if s.cfg.WindowsSandboxURL != "" {
		c := s.checkSandbox(r.Context(), s.cfg.WindowsSandboxURL)
		resp.WindowsSandbox = &c
	}
	if err := s.store.Ping(r.Context()); err != nil {
		resp.Store = component{OK: false, Detail: err.Error()}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) checkSandbox(ctx context.Context, base string) component {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return component{Detail: err.Error()}
	}
	res, err := s.http.Do(req)
	if err != nil {
		return component{Detail: "sandbox not reachable at " + base}
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return component{Detail: "sandbox returned " + res.Status}
	}
	return component{OK: true}
}

// --- settings ---

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.settings.View(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) putConnection(set func(context.Context, *settings.Update) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var u settings.Update
		if !readJSON(w, r, &u) {
			return
		}
		u.BaseURL = strings.TrimRight(strings.TrimSpace(u.BaseURL), "/")
		u.Model = strings.TrimSpace(u.Model)
		if u.BaseURL != "" && !isHTTPURL(u.BaseURL) {
			writeError(w, http.StatusBadRequest, "base_url must be an http(s) URL")
			return
		}
		if err := set(r.Context(), &u); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.getSettings(w, r)
	}
}

func (s *Server) deleteConnection(set func(context.Context, *settings.Update) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := set(r.Context(), nil); err != nil {
			s.internal(w, err)
			return
		}
		s.getSettings(w, r)
	}
}

type modelLister interface {
	ListModels(ctx context.Context) ([]string, error)
}

// testModel lists the models of the effective planner connection, or of a
// connection the user is about to save (request body).
func (s *Server) testModel(w http.ResponseWriter, r *http.Request) {
	b := s.settings.Planner(r.Context())
	if r.ContentLength > 0 {
		var in struct {
			Kind    agent.BackendKind `json:"kind"`
			BaseURL string            `json:"base_url"`
			Model   string            `json:"model"`
			APIKey  string            `json:"api_key"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		key := in.APIKey
		if key == "" && in.Kind == b.Kind {
			key = b.APIKey() // testing an edit without retyping the saved key
		}
		b = agent.Backend{Kind: in.Kind, BaseURL: strings.TrimRight(in.BaseURL, "/"), Model: in.Model}.WithAPIKey(key)
	}
	if !b.Configured() {
		writeError(w, http.StatusBadRequest, b.Reason)
		return
	}
	ag, err := models.New(b)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	lister, ok := ag.(modelLister)
	if !ok {
		writeError(w, http.StatusNotImplemented, fmt.Sprintf("testing %s connections is not supported", b.Kind))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	start := time.Now()
	list, err := lister.ListModels(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	found := b.Model == ""
	for _, m := range list {
		if m == b.Model || strings.TrimPrefix(m, "models/") == b.Model {
			found = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models": list, "model": b.Model, "model_found": found, "latency_ms": time.Since(start).Milliseconds(),
	})
}

func (s *Server) testSpeech(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text  string `json:"text"`
		Voice string `json:"voice"`
		// Connection, when set, previews unsaved Settings-page values.
		Connection *settings.Update `json:"connection"`
	}
	if r.ContentLength > 0 && !readJSON(w, r, &in) {
		return
	}
	sp := s.settings.Speech(r.Context())
	if in.Connection != nil {
		var err error
		if sp, err = s.settings.SpeechFor(r.Context(), *in.Connection); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if sp == nil {
		writeError(w, http.StatusBadRequest, "narration is off: choose a speech service in Settings")
		return
	}
	if in.Text == "" {
		in.Text = "Hi! This is how your demo narration will sound."
	}
	if len(in.Text) > 500 {
		in.Text = in.Text[:500]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	audio, err := sp.Speak(ctx, in.Text, in.Voice)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Write(audio)
}

// speechVoices lists the voices for a provider (default: the one in use).
func (s *Server) speechVoices(w http.ResponseWriter, r *http.Request) {
	p := tts.Provider(r.URL.Query().Get("provider"))
	if p == "" || p == "openai_compatible" {
		p = tts.OpenAI
		if r.URL.Query().Get("provider") == "" {
			if sp := s.settings.Speech(r.Context()); sp != nil {
				p = sp.Provider
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": p, "voices": tts.Voices(p)})
}

// --- apps ---

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.store.ListApps(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apps)
}

func validApp(w http.ResponseWriter, a *store.App) bool {
	if err := checkApp(a); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// checkApp tidies an app and says what is wrong with it, if anything.
func checkApp(a *store.App) error {
	a.Name = strings.TrimSpace(a.Name)
	a.URL = strings.TrimSpace(a.URL)
	a.Launch = strings.TrimSpace(a.Launch)
	if a.Name == "" {
		return errors.New("name is required")
	}
	switch a.Kind {
	case "", "web":
		a.Kind, a.Launch = "web", ""
		if !isHTTPURL(a.URL) {
			return errors.New("url must be an http(s) URL")
		}
	case "desktop", "windows":
		if a.URL != "" && !isHTTPURL(a.URL) {
			return errors.New("the download URL must be an http(s) URL")
		}
		if a.URL == "" && a.Launch == "" {
			return errors.New("a desktop app needs a download URL or a launch command")
		}
	case "computer":
		a.Launch = ""
		if a.URL != "" && !isHTTPURL(a.URL) {
			return errors.New("the start page must be an http(s) URL")
		}
	default:
		return errors.New(`kind must be "web", "desktop", "computer" or "windows"`)
	}
	return nil
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	var in store.App
	if !readJSON(w, r, &in) || !validApp(w, &in) {
		return
	}
	app, err := s.store.CreateApp(r.Context(), in)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, app)
}

func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in store.App
	if !readJSON(w, r, &in) || !validApp(w, &in) {
		return
	}
	in.ID = id
	if err := s.store.UpdateApp(r.Context(), in); err != nil {
		s.storeError(w, err)
		return
	}
	app, _ := s.store.GetApp(r.Context(), id)
	writeJSON(w, http.StatusOK, app)
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	demos, _ := s.store.ListDemos(r.Context())
	if err := s.store.DeleteApp(r.Context(), id); err != nil {
		s.storeError(w, err)
		return
	}
	for _, d := range demos {
		if d.AppID == id {
			os.RemoveAll(jobs.DemoDir(s.cfg.DataDir, d.ID))
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- demos ---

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
	s.wake()
	writeJSON(w, http.StatusCreated, demo)
}

// importDemo creates a demo from a storyboard YAML file ("demos as code").
// The app is matched by URL or created. The demo waits for review.
func (s *Server) importDemo(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sb, err := storyboard.Parse(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	kind := sb.App.Kind
	if kind == "" {
		kind = "web"
	}
	app, err := store.App{}, store.ErrNotFound
	if sb.App.URL != "" {
		app, err = s.store.FindAppByURL(ctx, sb.App.URL)
	}
	if errors.Is(err, store.ErrNotFound) {
		name := sb.App.Name
		if name == "" {
			name = cmp.Or(sb.App.URL, sb.App.Launch)
		}
		app, err = s.store.CreateApp(ctx, store.App{Name: name, Kind: kind, URL: sb.App.URL, Launch: sb.App.Launch})
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	demo, err := s.store.CreateDemoWithStatus(ctx, app.ID, sb.Goal, store.StatusNeedsReview)
	if err != nil {
		s.internal(w, err)
		return
	}
	path := filepath.Join(jobs.DemoDir(s.cfg.DataDir, demo.ID), "storyboard.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.internal(w, err)
		return
	}
	if err := sb.Save(path); err != nil {
		s.internal(w, err)
		return
	}
	if err := s.store.SetStoryboard(ctx, demo.ID, path, store.StatusNeedsReview); err != nil {
		s.internal(w, err)
		return
	}
	demo, _ = s.store.GetDemo(ctx, demo.ID)
	writeJSON(w, http.StatusCreated, demo)
}

func (s *Server) demo(w http.ResponseWriter, r *http.Request) (store.Demo, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Demo{}, false
	}
	d, err := s.store.GetDemo(r.Context(), id)
	if err != nil {
		s.storeError(w, err)
		return store.Demo{}, false
	}
	return d, true
}

func (s *Server) getDemo(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.demo(w, r); ok {
		writeJSON(w, http.StatusOK, d)
	}
}

// running reports whether the worker is busy with a demo.
func running(status string) bool {
	switch status {
	case store.StatusExploring, store.StatusRecording, store.StatusRendering:
		return true
	}
	return false
}

func (s *Server) deleteDemo(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	if running(d.Status) {
		writeError(w, http.StatusConflict, "the demo is "+d.Status+"; wait for it to finish")
		return
	}
	if err := s.store.DeleteDemo(r.Context(), d.ID); err != nil {
		s.storeError(w, err)
		return
	}
	os.RemoveAll(jobs.DemoDir(s.cfg.DataDir, d.ID))
	w.WriteHeader(http.StatusNoContent)
}

type storyboardResponse struct {
	Storyboard *storyboard.Storyboard `json:"storyboard"`
	// Shots[i] is true when step i has a screenshot.
	Shots []bool `json:"shots"`
}

func (s *Server) getStoryboard(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	if d.StoryboardPath == "" {
		writeError(w, http.StatusNotFound, "no storyboard yet")
		return
	}
	sb, err := storyboard.Load(d.StoryboardPath)
	if err != nil {
		s.internal(w, err)
		return
	}
	shots := make([]bool, len(sb.Steps))
	for i := range shots {
		_, err := os.Stat(jobs.ShotPath(s.cfg.DataDir, d.ID, i))
		shots[i] = err == nil
	}
	writeJSON(w, http.StatusOK, storyboardResponse{Storyboard: sb, Shots: shots})
}

func (s *Server) putStoryboard(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	if running(d.Status) || d.StoryboardPath == "" {
		writeError(w, http.StatusConflict, "the storyboard can't be edited while the demo is "+d.Status)
		return
	}
	var in struct {
		Storyboard storyboard.Storyboard `json:"storyboard"`
		// Shots maps each new step to the old step whose screenshot it
		// keeps (-1 for none), so reordering keeps pictures with steps.
		Shots []int `json:"shots"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	sb := &in.Storyboard
	if err := sb.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Shots != nil {
		if err := s.reorderShots(d.ID, in.Shots); err != nil {
			s.internal(w, err)
			return
		}
	}
	if err := sb.Save(d.StoryboardPath); err != nil {
		s.internal(w, err)
		return
	}
	s.getStoryboard(w, r)
}

// reorderShots renames screenshots to follow edited steps.
func (s *Server) reorderShots(id int64, from []int) error {
	dir := filepath.Join(jobs.DemoDir(s.cfg.DataDir, id), "shots")
	old := map[int][]byte{}
	for _, i := range from {
		if i >= 0 {
			if data, err := os.ReadFile(jobs.ShotPath(s.cfg.DataDir, id, i)); err == nil {
				old[i] = data
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for n, i := range from {
		if data, ok := old[i]; ok {
			if err := os.WriteFile(jobs.ShotPath(s.cfg.DataDir, id, n), data, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) downloadStoryboard(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	if d.StoryboardPath == "" {
		writeError(w, http.StatusNotFound, "no storyboard yet")
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="demo-%d.yaml"`, d.ID))
	http.ServeFile(w, r, d.StoryboardPath)
}

// transition moves a demo to status to from one of from, and wakes the worker.
func (s *Server) transition(to string, from ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, ok := s.demo(w, r)
		if !ok {
			return
		}
		if (to == store.StatusRecordQueued || to == store.StatusRenderQueued) && d.StoryboardPath == "" {
			writeError(w, http.StatusConflict, "there is no storyboard to record yet")
			return
		}
		d, err := s.store.Transition(r.Context(), d.ID, to, from...)
		if err != nil {
			s.storeError(w, err)
			return
		}
		s.wake()
		writeJSON(w, http.StatusOK, d)
	}
}

func (s *Server) getShot(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n > 10000 {
		writeError(w, http.StatusBadRequest, "bad step number")
		return
	}
	path := jobs.ShotPath(s.cfg.DataDir, d.ID, n)
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, "no screenshot for this step")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}

func (s *Server) getVideo(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	if d.VideoPath == "" {
		writeError(w, http.StatusNotFound, "no video yet")
		return
	}
	if r.URL.Query().Get("download") != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.mp4"`, fileName(d)))
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, d.VideoPath)
}

// fileName makes a download name from the goal.
func fileName(d store.Demo) string {
	var b strings.Builder
	for _, r := range strings.ToLower(d.Goal) {
		if b.Len() >= 50 {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = fmt.Sprintf("demo-%d", d.ID)
	}
	return name
}

func (s *Server) wake() {
	if s.worker != nil {
		s.worker.Wake()
	}
}

// --- helpers ---

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

func (s *Server) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.internal(w, err)
	}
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
		// Polling endpoints would flood the log.
		if strings.HasPrefix(r.URL.Path, "/api/") && !(r.Method == http.MethodGet && rec.status < 400) {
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
