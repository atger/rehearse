package server

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/settings"
	"github.com/atger/rehearse/internal/store"
)

// scriptedAsker answers each Ask with the next canned reply.
type scriptedAsker struct{ replies []string }

func (a *scriptedAsker) Ask(context.Context, string, string, map[string]any) (string, error) {
	r := a.replies[0]
	a.replies = a.replies[1:]
	return r, nil
}

func newChatServer(t *testing.T, a *scriptedAsker) (*httptest.Server, *store.Store, string) {
	t.Helper()
	cfg := config.FromLookup(func(string) (string, bool) { return "", false })
	cfg.SandboxURL = "http://127.0.0.1:1"
	cfg.DataDir = t.TempDir()
	st, err := store.Open(context.Background(), cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	set, _ := settings.Open(st, cfg)
	s := New(cfg, st, set, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.asker = func(context.Context) (agent.Asker, error) { return a, nil }
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, st, cfg.DataDir
}

func TestStartAndChat(t *testing.T) {
	a := &scriptedAsker{replies: []string{
		`{"app_id":0,"app_name":"","kind":"web","url":"","launch":"","goal":"","notes":"","question":""}`,
		`{"app_id":0,"app_name":"Todo","kind":"web","url":"https://demo.playwright.dev/todomvc/","launch":"","goal":"Add a todo and complete it.","notes":"","question":""}`,
		`{"reply":"Shortened the first line.","title":"","narration":[{"step":1,"text":"Type a todo."}],"remove":[2],"options":{"voice":"","captions":"","aspect":"","zoom":0,"pace_ms":0},"rehearse":false,"goal":""}`,
	}}
	srv, st, dataDir := newChatServer(t, a)

	// No link and no known app: a question, nothing started.
	code, body := do(t, srv, "POST", "/api/start", `{"text":"Make a video of adding a todo"}`)
	if code != 200 || body["question"] == "" || body["demo"] != nil {
		t.Fatalf("%d %v", code, body)
	}
	code, body = do(t, srv, "POST", "/api/start", `{"text":"Add a todo on https://demo.playwright.dev/todomvc/ and complete it"}`)
	if code != 201 {
		t.Fatalf("%d %v", code, body)
	}
	id := int64(body["demo"].(map[string]any)["id"].(float64))
	apps, _ := st.ListApps(context.Background())
	if len(apps) != 1 || apps[0].Name != "Todo" {
		t.Fatalf("apps %+v", apps)
	}
	msgs, _ := st.ListMessages(context.Background(), id)
	if len(msgs) != 2 || msgs[1].Data == nil {
		t.Fatalf("messages %+v", msgs)
	}

	// Chat while queued is refused.
	if code, _ := do(t, srv, "POST", "/api/demos/1/messages", `{"text":"shorter"}`); code != 409 {
		t.Fatalf("chat while queued: %d", code)
	}
	path := filepath.Join(dataDir, "sb.yaml")
	os.WriteFile(path, []byte(`version: 1
title: T
goal: Add a todo
app: {name: Todo, url: "https://demo.playwright.dev/todomvc/"}
steps:
  - {kind: type, selector: "#new", text: Buy milk, narration: Let's type a todo into the box.}
  - {kind: wait, wait_ms: 500}
  - {kind: done}
`), 0o644)
	st.SetStoryboard(context.Background(), id, path, store.StatusNeedsReview)

	code, body = do(t, srv, "POST", "/api/demos/1/messages", `{"text":"make the first line shorter and drop the pause"}`)
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	_, sb := do(t, srv, "GET", "/api/demos/1/storyboard", "")
	steps := sb["storyboard"].(map[string]any)["steps"].([]any)
	if len(steps) != 2 || steps[0].(map[string]any)["narration"] != "Type a todo." {
		t.Fatalf("steps %v", steps)
	}
	msgs, _ = st.ListMessages(context.Background(), id)
	if len(msgs) != 4 || msgs[3].Text != "Shortened the first line." {
		t.Fatalf("messages %+v", msgs)
	}
}
