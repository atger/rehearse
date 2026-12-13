package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/settings"
	"github.com/atger/rehearse/internal/store"
)

func newTestServer(t *testing.T, env map[string]string) *httptest.Server {
	t.Helper()
	cfg := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	cfg.SandboxURL = "http://127.0.0.1:1" // nothing listens here
	cfg.DataDir = t.TempDir()
	st, err := store.Open(context.Background(), cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	set, err := settings.Open(st, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(cfg, st, set, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	data, _ := io.ReadAll(res.Body)
	json.Unmarshal(data, &out)
	return res.StatusCode, out
}

func TestStatusWithoutModel(t *testing.T) {
	srv := newTestServer(t, nil)
	code, body := do(t, srv, "GET", "/api/status", "")
	if code != 200 {
		t.Fatalf("status code %d", code)
	}
	planner := body["planner"].(map[string]any)
	if planner["kind"] != "none" {
		t.Errorf("planner kind = %v, want none", planner["kind"])
	}
	if body["sandbox"].(map[string]any)["ok"] != false {
		t.Errorf("sandbox should be unreachable in tests")
	}
}

func TestStatusDoesNotLeakKeys(t *testing.T) {
	srv := newTestServer(t, map[string]string{"ANTHROPIC_API_KEY": "sk-super-secret"})
	res, err := http.Get(srv.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(data), "sk-super-secret") {
		t.Fatalf("API key leaked in /api/status: %s", data)
	}
}

func TestAppsAndDemosAPI(t *testing.T) {
	srv := newTestServer(t, nil)

	if code, _ := do(t, srv, "POST", "/api/apps", `{"name":"Acme","url":"ftp://x"}`); code != 400 {
		t.Errorf("bad URL accepted: %d", code)
	}
	code, app := do(t, srv, "POST", "/api/apps", `{"name":"Acme","url":"https://example.com"}`)
	if code != 201 {
		t.Fatalf("create app: %d %v", code, app)
	}
	id := app["id"].(float64)

	if code, _ := do(t, srv, "POST", "/api/demos", `{"app_id":999,"goal":"x"}`); code != 400 {
		t.Errorf("demo for missing app: %d", code)
	}
	code, demo := do(t, srv, "POST", "/api/demos", `{"app_id":`+jsonNum(id)+`,"goal":"Create an invoice"}`)
	if code != 201 || demo["status"] != "queued" {
		t.Fatalf("create demo: %d %v", code, demo)
	}
}

func TestPassword(t *testing.T) {
	srv := newTestServer(t, map[string]string{"APP_PASSWORD": "pw"})
	if code, _ := do(t, srv, "GET", "/api/status", ""); code != 401 {
		t.Errorf("no password: %d, want 401", code)
	}
	if code, _ := do(t, srv, "GET", "/api/health", ""); code != 200 {
		t.Errorf("health should stay open: %d", code)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/api/status", nil)
	req.SetBasicAuth("", "pw")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Errorf("with password: %d", res.StatusCode)
	}
}

func jsonNum(f float64) string {
	b, _ := json.Marshal(int64(f))
	return string(b)
}

func TestSettingsKeepKeysSecret(t *testing.T) {
	srv := newTestServer(t, nil)
	code, body := do(t, srv, "PUT", "/api/settings/planner",
		`{"kind":"anthropic","base_url":"","model":"claude-opus-5-5","voice":"","api_key":"sk-secret-123"}`)
	if code != 200 {
		t.Fatalf("save: %d %v", code, body)
	}
	_, status := do(t, srv, "GET", "/api/status", "")
	for _, b := range []map[string]any{body, status} {
		raw, _ := json.Marshal(b)
		if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "api_key_enc") {
			t.Fatalf("key leaked: %s", raw)
		}
	}
	if body["planner"].(map[string]any)["has_api_key"] != true {
		t.Errorf("has_api_key should be true: %v", body)
	}
	if status["planner"].(map[string]any)["source"] != "settings" {
		t.Errorf("saved planner not used: %v", status["planner"])
	}
	// Saving again without api_key keeps the key.
	do(t, srv, "PUT", "/api/settings/planner", `{"kind":"anthropic","base_url":"","model":"claude-sonnet-5-5","voice":"","api_key":null}`)
	_, body = do(t, srv, "GET", "/api/settings", "")
	if body["planner"].(map[string]any)["has_api_key"] != true {
		t.Errorf("key dropped on edit: %v", body)
	}
	// Removing falls back to .env (none here).
	_, body = do(t, srv, "DELETE", "/api/settings/planner", "")
	if body["effective"].(map[string]any)["kind"] != "none" {
		t.Errorf("want none after delete: %v", body)
	}
	if code, _ := do(t, srv, "PUT", "/api/settings/planner", `{"kind":"openai_compatible","base_url":"ftp://x","model":"m","voice":"","api_key":null}`); code != 400 {
		t.Errorf("bad URL accepted: %d", code)
	}
}

const importYAML = `version: 1
title: Add a todo
goal: Show how to add a todo
app:
  name: TodoMVC
  url: https://todomvc.com/examples/react/dist/
steps:
  - kind: type
    selector: '[data-testid="text-input"]'
    text: Record the demo
    narration: Type what needs doing.
  - kind: key
    text: Enter
  - kind: done
`

func TestImportReviewApprove(t *testing.T) {
	srv := newTestServer(t, nil)
	res, err := http.Post(srv.URL+"/api/demos/import", "application/yaml", strings.NewReader(importYAML))
	if err != nil {
		t.Fatal(err)
	}
	var demo map[string]any
	json.NewDecoder(res.Body).Decode(&demo)
	res.Body.Close()
	if res.StatusCode != 201 || demo["status"] != "needs_review" {
		t.Fatalf("import: %d %v", res.StatusCode, demo)
	}
	id := fmt.Sprint(demo["id"])

	code, sb := do(t, srv, "GET", "/api/demos/"+id+"/storyboard", "")
	if code != 200 {
		t.Fatalf("get storyboard: %d %v", code, sb)
	}
	steps := sb["storyboard"].(map[string]any)["steps"].([]any)
	if len(steps) != 3 || steps[0].(map[string]any)["selector"] != `[data-testid="text-input"]` {
		t.Fatalf("steps: %v", steps)
	}

	// Edit the narration and save.
	board := sb["storyboard"].(map[string]any)
	steps[0].(map[string]any)["narration"] = "Type your first todo."
	edited, _ := json.Marshal(map[string]any{"storyboard": board, "shots": []int{0, 1, 2}})
	if code, body := do(t, srv, "PUT", "/api/demos/"+id+"/storyboard", string(edited)); code != 200 {
		t.Fatalf("put: %d %v", code, body)
	}
	_, sb = do(t, srv, "GET", "/api/demos/"+id+"/storyboard", "")
	if n := sb["storyboard"].(map[string]any)["steps"].([]any)[0].(map[string]any)["narration"]; n != "Type your first todo." {
		t.Fatalf("edit not saved: %v", n)
	}
	// An invalid edit is rejected.
	board["version"] = 7
	bad, _ := json.Marshal(map[string]any{"storyboard": board})
	if code, _ := do(t, srv, "PUT", "/api/demos/"+id+"/storyboard", string(bad)); code != 400 {
		t.Fatalf("invalid storyboard accepted: %d", code)
	}

	if code, d := do(t, srv, "POST", "/api/demos/"+id+"/approve", ""); code != 200 || d["status"] != "record_queued" {
		t.Fatalf("approve: %d %v", code, d)
	}
	if code, _ := do(t, srv, "POST", "/api/demos/"+id+"/approve", ""); code != 409 {
		t.Fatalf("second approve: want 409, got %d", code)
	}
	if code, _ := do(t, srv, "GET", "/api/demos/"+id+"/video", ""); code != 404 {
		t.Fatalf("video before render: want 404, got %d", code)
	}
	res, _ = http.Get(srv.URL + "/api/demos/" + id + "/storyboard.yaml")
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(data), "Type your first todo.") {
		t.Fatalf("yaml download: %s", data)
	}
}
