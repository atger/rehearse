// Package replay performs an approved storyboard in the sandbox: once to
// record the take (no model calls, at a human pace), and, when the app has
// changed, to repair the steps that no longer match.
package replay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/rehearsal"
	"github.com/atger/rehearse/internal/sandbox"
	"github.com/atger/rehearse/internal/storyboard"
)

// Player is the sandbox: a browser that can also record the screen.
type Player interface {
	rehearsal.Browser
	StartRecording(ctx context.Context) (string, error)
	StopRecording(ctx context.Context) (string, error)
}

// Event is one performed step, timed against the recording.
type Event struct {
	Step   int
	Action agent.Action
	AtMS   int
	EndMS  int
	// ClickMS is when the mouse button went down; 0 when nothing was clicked.
	ClickMS   int
	X, Y      int
	Narration string
}

// Take is one recording.
type Take struct {
	// File is the recording's name in the recordings directory.
	File       string
	Events     []Event
	DurationMS int
}

// StepError is a step that could not be performed.
type StepError struct {
	Step int // zero-based
	Err  error
}

func (e *StepError) Error() string { return fmt.Sprintf("step %d: %v", e.Step+1, e.Err) }
func (e *StepError) Unwrap() error { return e.Err }

// Options tune a recording.
type Options struct {
	// Narration[i] is how long step i's narration lasts; the next step
	// waits for it to finish.
	Narration []time.Duration
	// LeadIn and Tail are still frames before the first and after the last step.
	LeadIn, Tail time.Duration
	// OnStep reports progress.
	OnStep func(step int)
}

// pause is how long to hold after a step.
func pause(sb *storyboard.Storyboard, i int) time.Duration {
	ms := sb.Steps[i].PauseMS
	if ms == 0 {
		ms = sb.Options.PaceMS
	}
	if ms == 0 {
		ms = 800
	}
	return time.Duration(ms) * time.Millisecond
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Record opens the app, records the screen and performs every step. If a
// step fails, recording stops and a *StepError is returned.
func Record(ctx context.Context, p Player, sb *storyboard.Storyboard, opt Options) (take Take, err error) {
	if opt.LeadIn == 0 {
		opt.LeadIn = 1200 * time.Millisecond
	}
	if opt.Tail == 0 {
		opt.Tail = 1500 * time.Millisecond
	}
	if _, err := p.Open(ctx, sb.App.Sandbox()); err != nil {
		return take, fmt.Errorf("opening %s: %w", sb.App.URL, err)
	}
	file, err := p.StartRecording(ctx)
	if err != nil {
		return take, err
	}
	started := time.Now()
	recording := true
	defer func() {
		if recording {
			// Stop even if ctx was cancelled, so FFmpeg is not left running.
			stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			p.StopRecording(stopCtx)
		}
	}()
	if err := sleep(ctx, opt.LeadIn); err != nil {
		return take, err
	}
	for i, step := range sb.Steps {
		if step.Kind == agent.Done {
			continue
		}
		if opt.OnStep != nil {
			opt.OnStep(i)
		}
		begin := time.Now()
		t, err := p.Act(ctx, step.Action, true)
		if err != nil {
			var actErr *sandbox.ActionError
			if errors.As(err, &actErr) {
				return take, &StepError{Step: i, Err: err}
			}
			return take, err
		}
		take.Events = append(take.Events, Event{
			Step: i, Action: step.Action, AtMS: t.AtMS, EndMS: t.EndMS, ClickMS: t.ClickMS, X: t.X, Y: t.Y, Narration: step.Narration,
		})
		hold := pause(sb, i)
		if i < len(opt.Narration) {
			// Let the narration finish (it starts with the action), plus a breath.
			hold = max(hold, opt.Narration[i]+300*time.Millisecond-time.Since(begin))
		}
		if err := sleep(ctx, hold); err != nil {
			return take, err
		}
	}
	if err := sleep(ctx, opt.Tail); err != nil {
		return take, err
	}
	recording = false
	take.File, err = p.StopRecording(ctx)
	if take.File == "" {
		take.File = file
	}
	take.DurationMS = int(time.Since(started).Milliseconds())
	return take, err
}

// Repair replays the storyboard quickly without recording. When a step
// fails, the agent is shown the screen and asked to perform just that step;
// the storyboard is updated with what worked. It returns how many steps
// were repaired.
func Repair(ctx context.Context, p rehearsal.Browser, ag agent.Agent, sb *storyboard.Storyboard, onRepair func(step int, a agent.Action)) (int, error) {
	if _, err := p.Open(ctx, sb.App.Sandbox()); err != nil {
		return 0, err
	}
	repaired := 0
	for i := range sb.Steps {
		step := &sb.Steps[i]
		if step.Kind == agent.Done {
			continue
		}
		_, err := p.Act(ctx, step.Action, false)
		var actErr *sandbox.ActionError
		if err == nil {
			continue
		}
		if !errors.As(err, &actErr) {
			return repaired, err
		}
		if ag == nil {
			return repaired, &StepError{Step: i, Err: fmt.Errorf("%w (no model configured to repair it)", err)}
		}
		fixed, err := repairStep(ctx, p, ag, sb, i, actErr.Message)
		if err != nil {
			return repaired, &StepError{Step: i, Err: err}
		}
		step.Action = fixed
		repaired++
		if onRepair != nil {
			onRepair(i, fixed)
		}
	}
	return repaired, nil
}

// repairStep asks the agent to redo step i on the current screen.
func repairStep(ctx context.Context, p rehearsal.Browser, ag agent.Agent, sb *storyboard.Storyboard, i int, failure string) (agent.Action, error) {
	old := sb.Steps[i].Action
	goal := fmt.Sprintf("Do exactly one step of a demo of %q: %s %q", sb.Goal, old.Kind, old.Label)
	if old.Text != "" {
		goal += fmt.Sprintf(" with text %q", old.Text)
	}
	goal += ". The saved target no longer matches the app (" + failure + "). Find the element that now does the same thing. Return only that one action."
	history := []agent.Step{}
	for attempt := 0; attempt < 3; attempt++ {
		obs, err := p.Observe(ctx)
		if err != nil {
			return old, err
		}
		actions, err := ag.Step(ctx, goal, history, obs)
		if err != nil {
			history = append(history, agent.Step{Action: agent.Action{Kind: agent.Wait}, Result: "invalid answer: " + err.Error()})
			continue
		}
		a := actions[0]
		if a.Kind == agent.Done {
			return old, errors.New("the agent could not find a replacement")
		}
		// Keep the approved narration and text; only the target changes.
		a.Narration, a.Label = old.Narration, firstNonEmpty(a.Label, old.Label)
		if old.Kind == agent.Type || old.Kind == agent.Key || old.Kind == agent.Navigate {
			a.Kind, a.Text = old.Kind, old.Text
		}
		t, err := p.Act(ctx, a, false)
		if err != nil {
			history = append(history, agent.Step{Action: a, Result: "failed: " + err.Error()})
			continue
		}
		a.ElementID = ""
		if t.Selector != "" {
			a.Selector = t.Selector
		}
		if t.X != 0 || t.Y != 0 {
			a.X, a.Y = t.X, t.Y
		}
		return a, nil
	}
	return old, errors.New("could not repair the step after 3 attempts")
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
