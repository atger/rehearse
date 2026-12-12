package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/store"
)

func newTestServer(t *testing.T, env map[string]string) *httptest.Server {
	t.Helper()
	cfg := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	cfg.SandboxURL = "http://127.0.0.1:1" // nothing listens here
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer(New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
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
