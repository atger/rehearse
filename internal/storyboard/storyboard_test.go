package storyboard

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/atger/rehearse/internal/agent"
)

func TestLoadExample(t *testing.T) {
	sb, err := Load(filepath.Join("..", "..", "examples", "invoice-demo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sb.Steps) != 5 {
		t.Fatalf("steps = %d, want 5", len(sb.Steps))
	}
	if sb.Steps[1].Kind != agent.Click || sb.Steps[1].Selector != `role=button[name="New invoice"]` {
		t.Errorf("step 2 = %+v", sb.Steps[1])
	}
	if sb.Steps[3].PauseMS != 1500 {
		t.Errorf("step 4 pause = %d", sb.Steps[3].PauseMS)
	}
}

func TestRoundTrip(t *testing.T) {
	in := &Storyboard{
		Version: FormatVersion,
		Goal:    "Show the dashboard",
		App:     App{Name: "Demo", URL: "https://example.com"},
		Steps: []Step{
			{Action: agent.Action{Kind: agent.Navigate, Text: "https://example.com/dashboard", Narration: "Open the dashboard."}},
			{Action: agent.Action{Kind: agent.Done}},
		},
	}
	path := filepath.Join(t.TempDir(), "sb.yaml")
	if err := in.Save(path); err != nil {
		t.Fatal(err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Steps[0].Text != "https://example.com/dashboard" || out.Steps[0].Narration != "Open the dashboard." {
		t.Fatalf("round trip lost data: %+v", out.Steps[0])
	}
}

func TestValidateErrors(t *testing.T) {
	_, err := Parse([]byte("version: 2\ngoal: ''\napp: {url: ''}\noptions: {aspect: '4:3'}\nsteps:\n  - kind: click\n"))
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"version", "goal", "app.url", "aspect", "step 1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	_, err := Parse([]byte("version: 1\ngoal: g\napp: {url: u}\nsteps: []\nnarator: typo\n"))
	if err == nil {
		t.Fatal("expected an error for an unknown field")
	}
}

func TestComputerKind(t *testing.T) {
	sb := &Storyboard{Version: FormatVersion, Goal: "Install Axon", App: App{Name: "Axon", Kind: "computer"},
		Steps: []Step{{Action: agent.Action{Kind: agent.Wait, Text: "Setting up axon"}}}}
	if err := sb.Validate(); err != nil {
		t.Fatalf("computer app without a start page should be valid: %v", err)
	}
	if got := sb.App.Sandbox().Kind; got != "computer" {
		t.Fatalf("sandbox kind = %q", got)
	}
	sb.App.Kind = "vm"
	if err := sb.Validate(); err == nil {
		t.Fatal("unknown kind should fail")
	}
}
