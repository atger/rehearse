package assist

import (
	"context"
	"strings"
	"testing"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/storyboard"
)

type fakeAsker struct {
	answer string
	got    string
}

func (f *fakeAsker) Ask(_ context.Context, _, user string, schema map[string]any) (string, error) {
	f.got = user
	return f.answer, nil
}

func TestReadBriefNewApp(t *testing.T) {
	m := &fakeAsker{answer: "```json\n" + `{"app_id":0,"app_name":"Axon","kind":"computer","url":"https://exaflux.io/download","launch":"","goal":"Download Axon for Ubuntu, install it and open it.","notes":"","question":""}` + "\n```"}
	b, err := ReadBrief(context.Background(), m, "Show how to download Axon from https://exaflux.io/download and install it on Ubuntu", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.AppID != 0 || b.Kind != "computer" || b.URL != "https://exaflux.io/download" || b.Question != "" {
		t.Fatalf("got %+v", b)
	}
}

func TestBriefCleanRejectsInventedURLAndReusesApp(t *testing.T) {
	apps := []KnownApp{{ID: 7, Name: "Todo", Kind: "web", URL: "https://demo.playwright.dev/todomvc/"}}
	b := Brief{AppID: 99, AppName: "Todo", Kind: "web", URL: "https://invented.example.com", Goal: "Add a todo"}.
		Clean("Add a todo on https://demo.playwright.dev/todomvc/", apps)
	if b.AppID != 7 || b.URL != "https://demo.playwright.dev/todomvc/" {
		t.Fatalf("got %+v", b)
	}
	// Same name, another site: a new app, so the video starts at the given link.
	other := []KnownApp{{ID: 1, Name: "TodoMVC", Kind: "web", URL: "https://todomvc.com/examples/react/dist/"}}
	b = Brief{AppID: 1, AppName: "TodoMVC", Kind: "web", Goal: "Add a todo"}.Clean("Add a todo on https://demo.playwright.dev/todomvc/", other)
	if b.AppID != 0 || b.URL != "https://demo.playwright.dev/todomvc/" {
		t.Fatalf("got %+v", b)
	}
	b = Brief{Kind: "web", Goal: "Add a todo"}.Clean("Add a todo", nil)
	if b.Question == "" {
		t.Fatal("a web app with no URL should ask for one")
	}
	b = Brief{Kind: "web"}.Clean("Sign up on https://app.acme.io/start.", nil)
	if b.URL != "https://app.acme.io/start" || b.AppName != "Acme" || b.Goal != "Sign up on" {
		t.Fatalf("got %+v", b)
	}
}

func TestEditApply(t *testing.T) {
	sb := &storyboard.Storyboard{Title: "Old", Steps: []storyboard.Step{
		{Action: agent.Action{Kind: agent.Click, Label: "Download", Narration: "Let's download it."}},
		{Action: agent.Action{Kind: agent.Wait, Text: "Completed"}},
		{Action: agent.Action{Kind: agent.Click, Label: "Terminal"}},
		{Action: agent.Action{Kind: agent.Done}},
	}}
	e := Edit{
		Title:     "Install Axon",
		Narration: []NarrationEdit{{Step: 1, Text: "Download the Debian package."}, {Step: 9, Text: "ignored"}},
		Remove:    []int{2, 4},
		Options:   OptionsEdit{Captions: "on", PaceMS: 400, Zoom: 7},
	}
	kept, changes := e.Apply(sb)
	if sb.Title != "Install Axon" || sb.Steps[0].Narration != "Download the Debian package." {
		t.Fatalf("got %+v", sb)
	}
	if len(sb.Steps) != 3 || len(kept) != 3 || kept[1] != 2 || sb.Steps[2].Kind != agent.Done {
		t.Fatalf("the wait should be cut and the end kept: %v %+v", kept, sb.Steps)
	}
	if !sb.Options.Captions || sb.Options.PaceMS != 400 || sb.Options.Zoom != 0 {
		t.Fatalf("options %+v", sb.Options)
	}
	if len(changes) != 5 {
		t.Fatalf("changes %q", changes)
	}
}

func TestAskEditDescribesSteps(t *testing.T) {
	m := &fakeAsker{answer: `{"reply":"Done.","title":"","narration":[],"remove":[],"options":{"voice":"","captions":"","aspect":"","zoom":0,"pace_ms":0},"rehearse":false,"goal":""}`}
	sb := &storyboard.Storyboard{Steps: []storyboard.Step{{Action: agent.Action{Kind: agent.Type, Text: "axon &", Label: "Terminal", Narration: "Start it."}}}}
	e, err := AskEdit(context.Background(), m, sb, []string{"user: hi"}, "shorter please")
	if err != nil || e.Reply != "Done." {
		t.Fatal(e, err)
	}
	for _, want := range []string{`1. type "axon &" into Terminal — narration: "Start it."`, "user: hi", "shorter please"} {
		if !strings.Contains(m.got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, m.got)
		}
	}
}
