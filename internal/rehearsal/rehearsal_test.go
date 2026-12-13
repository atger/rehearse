package rehearsal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/sandbox"
)

// scripted returns one prepared answer per turn.
type scripted struct {
	turns   [][]agent.Action
	n       int
	history []agent.Step
}

func (s *scripted) Name() string { return "test" }
func (s *scripted) Step(_ context.Context, _ string, h []agent.Step, _ agent.Observation) ([]agent.Action, error) {
	s.history = h
	if s.n >= len(s.turns) {
		return []agent.Action{{Kind: agent.Done}}, nil
	}
	s.n++
	if s.turns[s.n-1] == nil {
		return nil, errors.New("bad json")
	}
	return s.turns[s.n-1], nil
}

// fakeBrowser fails clicks on element "404" and gives element 3 a selector.
type fakeBrowser struct{ acts []agent.Action }

func (b *fakeBrowser) Open(context.Context, sandbox.App) (agent.Observation, error) {
	return agent.Observation{Screenshot: []byte("shot")}, nil
}
func (b *fakeBrowser) Observe(context.Context) (agent.Observation, error) {
	return agent.Observation{Screenshot: []byte("shot")}, nil
}
func (b *fakeBrowser) Act(_ context.Context, a agent.Action, _ bool) (sandbox.Target, error) {
	b.acts = append(b.acts, a)
	if a.ElementID == "404" {
		return sandbox.Target{}, &sandbox.ActionError{Message: "element not found"}
	}
	if a.ElementID == "3" {
		return sandbox.Target{Selector: "#save", X: 10, Y: 20}, nil
	}
	return sandbox.Target{}, nil
}

func TestRunKeepsOnlyWorkingSteps(t *testing.T) {
	ag := &scripted{turns: [][]agent.Action{
		{{Kind: agent.Click, ElementID: "404", Label: "Ghost"}, {Kind: agent.Key, Text: "Enter"}}, // fails; rest of batch skipped
		nil, // invalid answer, retried
		{{Kind: agent.Click, ElementID: "3", Label: "Save", Narration: "Save it."}},
	}}
	br := &fakeBrowser{}
	res, err := Run(context.Background(), ag, br, "save", sandbox.App{URL: "https://x"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Finished || len(res.Steps) != 1 {
		t.Fatalf("finished=%v steps=%+v", res.Finished, res.Steps)
	}
	s := res.Steps[0]
	if s.ElementID != "" || s.Selector != "#save" || s.X != 10 || s.Narration != "Save it." {
		t.Fatalf("step not made durable: %+v", s)
	}
	if len(br.acts) != 2 {
		t.Fatalf("the Enter after a failed click should be skipped; acts=%+v", br.acts)
	}
	if len(ag.history) != 3 || ag.history[0].Result != "failed: element not found" {
		t.Fatalf("history should tell the model what failed: %+v", ag.history)
	}
	if len(res.Shots) != 1 || string(res.Shots[0]) != "shot" {
		t.Fatalf("shots: %v", res.Shots)
	}
}

func TestRunGivesUp(t *testing.T) {
	var turns [][]agent.Action
	for i := 0; i < 10; i++ {
		turns = append(turns, []agent.Action{{Kind: agent.Click, ElementID: "404"}})
	}
	_, err := Run(context.Background(), &scripted{turns: turns}, &fakeBrowser{}, "g", sandbox.App{URL: "https://x"}, Options{MaxFailures: 3})
	if !errors.Is(err, ErrGaveUp) {
		t.Fatalf("want ErrGaveUp, got %v", err)
	}
}

// failing returns its errors in order, then finishes.
type failing struct {
	errs  []error
	calls int
	seen  []agent.Step
}

func (f *failing) Name() string { return "test" }
func (f *failing) Step(_ context.Context, _ string, h []agent.Step, _ agent.Observation) ([]agent.Action, error) {
	f.calls++
	f.seen = h
	if f.calls <= len(f.errs) {
		return nil, f.errs[f.calls-1]
	}
	return []agent.Action{{Kind: agent.Done}}, nil
}

func TestRunStopsOnRefusedRequest(t *testing.T) {
	noCredit := &agent.ServiceError{Status: 402, Err: errors.New("add usage credits")}
	ag := &failing{errs: []error{noCredit, noCredit}}
	res, err := Run(context.Background(), ag, &fakeBrowser{}, "g", sandbox.App{URL: "https://x"}, Options{})
	if !errors.Is(err, noCredit) || errors.Is(err, ErrGaveUp) {
		t.Fatalf("want the 402 error, got %v", err)
	}
	if ag.calls != 1 {
		t.Fatalf("asked the model %d times, want 1", ag.calls)
	}
	if res.Finished {
		t.Fatal("should not be finished")
	}
}

func TestRunRetriesRateLimits(t *testing.T) {
	limited := &agent.ServiceError{Status: 429, Err: errors.New("slow down")}
	ag := &failing{errs: []error{limited, limited}}
	res, err := Run(context.Background(), ag, &fakeBrowser{}, "g", sandbox.App{URL: "https://x"}, Options{RetryDelay: time.Millisecond})
	if err != nil || !res.Finished {
		t.Fatalf("want finished, got %v (finished=%v)", err, res.Finished)
	}
	if res.Turns != 1 {
		t.Fatalf("turns = %d, want 1 (failed requests are not turns)", res.Turns)
	}
	if len(ag.seen) != 0 {
		t.Fatalf("the model was told about server errors: %+v", ag.seen)
	}
}
