// Package rehearsal runs the agent against the app until the goal is shown,
// and turns what worked into storyboard steps. Mistakes and retries are kept
// out of the storyboard, so they never reach the video.
package rehearsal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/sandbox"
	"github.com/atger/rehearse/internal/storyboard"
)

// Browser is the part of the sandbox a rehearsal uses.
type Browser interface {
	Open(ctx context.Context, app sandbox.App) (agent.Observation, error)
	Observe(ctx context.Context) (agent.Observation, error)
	Act(ctx context.Context, a agent.Action, human bool) (sandbox.Target, error)
}

// Options tune a rehearsal.
type Options struct {
	// MaxTurns caps the number of model calls. Default 30.
	MaxTurns int
	// MaxFailures stops the rehearsal after this many failed actions in a
	// row. Default 5.
	MaxFailures int
	// OnStep is called after every action (for progress and logs).
	OnStep func(Progress)
	// RetryDelay is the first wait after a rate limit or server error; it
	// doubles with each failure in a row. Default 5s.
	RetryDelay time.Duration
}

func (o Options) retryDelay(failures int) time.Duration {
	d := o.RetryDelay
	if d <= 0 {
		d = 5 * time.Second
	}
	return d << (failures - 1)
}

// Progress describes one attempted action.
type Progress struct {
	Turn   int
	Action agent.Action
	Result string
	Kept   bool
}

// Result is the outcome of a rehearsal.
type Result struct {
	Steps []storyboard.Step
	// Shots[i] is the screen before Steps[i], for the review page.
	Shots [][]byte
	// Finished is true when the agent said the goal is done.
	Finished bool
	// Turns is the number of model calls made.
	Turns int
}

// ErrGaveUp means the agent failed too many actions in a row.
var ErrGaveUp = errors.New("too many failed actions in a row")

// Run rehearses goal on the app.
func Run(ctx context.Context, ag agent.Agent, br Browser, goal string, app sandbox.App, opt Options) (Result, error) {
	if opt.MaxTurns <= 0 {
		opt.MaxTurns = 30
	}
	if opt.MaxFailures <= 0 {
		opt.MaxFailures = 5
	}
	var res Result
	obs, err := br.Open(ctx, app)
	if err != nil {
		return res, fmt.Errorf("opening the app: %w", err)
	}
	var history []agent.Step
	failures := 0
	for res.Turns < opt.MaxTurns {
		res.Turns++
		actions, err := ag.Step(ctx, goal, history, obs)
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			// The model server refused the request (bad key, no credit,
			// unknown model): asking again won't help, and the model never
			// saw the request, so don't tell it its answer was invalid.
			if svcErr, ok := errors.AsType[*agent.ServiceError](err); ok {
				if !svcErr.Retryable() {
					return res, fmt.Errorf("the model server refused the request: %w", err)
				}
				failures++
				if failures >= opt.MaxFailures {
					return res, fmt.Errorf("the model server kept failing: %w", err)
				}
				select {
				case <-ctx.Done():
					return res, ctx.Err()
				case <-time.After(opt.retryDelay(failures)):
				}
				res.Turns-- // no answer came back, so this was not a turn
				continue
			}
			// One bad answer (invalid JSON, no actions) is not fatal: tell the
			// model and ask again.
			failures++
			history = append(history, agent.Step{Action: agent.Action{Kind: agent.Wait}, Result: "your last answer was invalid: " + err.Error()})
			if failures >= opt.MaxFailures {
				return res, fmt.Errorf("%w: %v", ErrGaveUp, err)
			}
			continue
		}
		for _, a := range actions {
			if a.Kind == agent.Done {
				res.Finished = true
				return res, nil
			}
			before := obs.Screenshot
			target, err := br.Act(ctx, a, false)
			step := agent.Step{Action: a, Result: "ok"}
			var actErr *sandbox.ActionError
			switch {
			case errors.As(err, &actErr):
				step.Result = "failed: " + actErr.Message
			case err != nil:
				return res, err
			}
			history = append(history, step)
			kept := err == nil
			if kept {
				failures = 0
				res.Steps = append(res.Steps, toStoryboard(a, target))
				res.Shots = append(res.Shots, before)
			} else {
				failures++
			}
			if opt.OnStep != nil {
				opt.OnStep(Progress{Turn: res.Turns, Action: a, Result: step.Result, Kept: kept})
			}
			if failures >= opt.MaxFailures {
				return res, ErrGaveUp
			}
			if !kept {
				break // the rest of the batch was planned for a screen that didn't happen
			}
			// No new observation inside a batch: observing renumbers the
			// element IDs the rest of the batch refers to.
		}
		if obs, err = br.Observe(ctx); err != nil {
			return res, err
		}
	}
	return res, nil
}

// toStoryboard swaps the temporary element ID for the stable selector the
// sandbox found, keeping the clicked point as a fallback.
func toStoryboard(a agent.Action, t sandbox.Target) storyboard.Step {
	a.ElementID = ""
	if t.Selector != "" {
		a.Selector = t.Selector
	}
	if t.X != 0 || t.Y != 0 {
		a.X, a.Y = t.X, t.Y
	}
	return storyboard.Step{Action: a}
}
