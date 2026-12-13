package replay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/sandbox"
	"github.com/atger/rehearse/internal/storyboard"
)

type fakePlayer struct {
	broken    string // selector that no longer exists
	started   time.Time
	acts      []agent.Action
	recording bool
}

func (p *fakePlayer) Open(context.Context, sandbox.App) (agent.Observation, error) {
	return agent.Observation{}, nil
}
func (p *fakePlayer) Observe(context.Context) (agent.Observation, error) {
	return agent.Observation{UITree: `[7] button "Save changes"`}, nil
}
func (p *fakePlayer) Act(_ context.Context, a agent.Action, human bool) (sandbox.Target, error) {
	p.acts = append(p.acts, a)
	if a.Selector != "" && a.Selector == p.broken {
		return sandbox.Target{}, &sandbox.ActionError{Message: "element not found: " + a.Selector}
	}
	t := sandbox.Target{X: 100, Y: 50}
	if a.ElementID == "7" {
		t.Selector = "#save-changes"
	}
	if p.recording {
		t.AtMS = int(time.Since(p.started).Milliseconds())
		t.EndMS = t.AtMS + 5
	}
	return t, nil
}
func (p *fakePlayer) StartRecording(context.Context) (string, error) {
	p.recording, p.started = true, time.Now()
	return "rec.mp4", nil
}
func (p *fakePlayer) StopRecording(context.Context) (string, error) {
	p.recording = false
	return "rec.mp4", nil
}

func board() *storyboard.Storyboard {
	return &storyboard.Storyboard{
		Version: 1, Goal: "g", App: storyboard.App{URL: "https://x"}, Options: storyboard.Options{PaceMS: 10},
		Steps: []storyboard.Step{
			{Action: agent.Action{Kind: agent.Click, Selector: "#a", Label: "A", Narration: "First."}},
			{Action: agent.Action{Kind: agent.Click, Selector: "#save", Label: "Save", Narration: "Save it."}},
			{Action: agent.Action{Kind: agent.Done}},
		},
	}
}

func TestRecordWaitsForNarration(t *testing.T) {
	p := &fakePlayer{}
	take, err := Record(context.Background(), p, board(), Options{
		Narration: []time.Duration{200 * time.Millisecond, 0},
		LeadIn:    time.Millisecond, Tail: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if take.File != "rec.mp4" || len(take.Events) != 2 {
		t.Fatalf("take: %+v", take)
	}
	// Step 2 starts only after step 1's narration (200ms + 300ms breath).
	if gap := take.Events[1].AtMS - take.Events[0].AtMS; gap < 480 {
		t.Fatalf("second step started %dms after the first; narration was cut off", gap)
	}
}

func TestRecordReportsBrokenStep(t *testing.T) {
	p := &fakePlayer{broken: "#save"}
	_, err := Record(context.Background(), p, board(), Options{LeadIn: time.Millisecond, Tail: time.Millisecond})
	var se *StepError
	if !errors.As(err, &se) || se.Step != 1 {
		t.Fatalf("want StepError for step 2, got %v", err)
	}
	if p.recording {
		t.Fatal("recording left running after a failure")
	}
}

type fixer struct{}

func (fixer) Name() string { return "fixer" }
func (fixer) Step(context.Context, string, []agent.Step, agent.Observation) ([]agent.Action, error) {
	return []agent.Action{{Kind: agent.Click, ElementID: "7", Label: "Save changes"}}, nil
}

func TestRepairUpdatesBrokenStep(t *testing.T) {
	sb := board()
	n, err := Repair(context.Background(), &fakePlayer{broken: "#save"}, fixer{}, sb, nil)
	if err != nil || n != 1 {
		t.Fatalf("repaired %d, err %v", n, err)
	}
	got := sb.Steps[1]
	if got.Selector != "#save-changes" || got.ElementID != "" || got.Narration != "Save it." {
		t.Fatalf("repaired step: %+v", got)
	}
	if _, err := Repair(context.Background(), &fakePlayer{broken: "#a"}, nil, board(), nil); err == nil {
		t.Fatal("repair without a model should fail")
	}
}
