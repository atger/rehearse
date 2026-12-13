// Package agent defines the shared action format and the Agent interface.
//
// Every model backend (OpenAI-compatible servers, Claude, Gemini) translates
// its output into Actions. Nothing outside this package and its adapters knows
// which model produced a step, so a storyboard explored by one model can be
// replayed with no model at all.
package agent

import (
	"context"
	"errors"
	"fmt"
)

// ActionKind is what the sandbox should do.
type ActionKind string

const (
	Click       ActionKind = "click"
	DoubleClick ActionKind = "double_click"
	Type        ActionKind = "type"
	Key         ActionKind = "key"
	Scroll      ActionKind = "scroll"
	Navigate    ActionKind = "navigate"
	Wait        ActionKind = "wait"
	Drag        ActionKind = "drag"
	// Done means the agent believes the goal is complete.
	Done ActionKind = "done"
)

var validKinds = map[ActionKind]bool{
	Click: true, DoubleClick: true, Type: true, Key: true, Scroll: true,
	Navigate: true, Wait: true, Drag: true, Done: true,
}

// Action is one step the sandbox performs. Targets are given by ElementID
// (from the UI tree) or Selector when possible, and by X/Y screen
// coordinates otherwise.
type Action struct {
	Kind      ActionKind `json:"kind" yaml:"kind"`
	ElementID string     `json:"element_id,omitempty" yaml:"element_id,omitempty"`
	// Selector is a stable Playwright selector for the target. The sandbox
	// fills it in during rehearsal so replay finds the element again;
	// element IDs only last for one observation.
	Selector string `json:"selector,omitempty" yaml:"selector,omitempty"`
	// Label is a human-readable description of the target ("Save button").
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
	X     int    `json:"x,omitempty" yaml:"x,omitempty"`
	Y     int    `json:"y,omitempty" yaml:"y,omitempty"`
	// ToX/ToY are the end point of a drag.
	ToX int `json:"to_x,omitempty" yaml:"to_x,omitempty"`
	ToY int `json:"to_y,omitempty" yaml:"to_y,omitempty"`
	// Text is typed text, a key name ("Enter"), or a URL for Navigate.
	Text string `json:"text,omitempty" yaml:"text,omitempty"`
	// ScrollY is the scroll amount in pixels; negative scrolls up.
	ScrollY int `json:"scroll_y,omitempty" yaml:"scroll_y,omitempty"`
	// WaitMS is the pause for Wait.
	WaitMS int `json:"wait_ms,omitempty" yaml:"wait_ms,omitempty"`
	// Narration is the voiceover line for this step.
	Narration string `json:"narration,omitempty" yaml:"narration,omitempty"`
}

// Validate checks that an action has the fields its kind needs.
func (a Action) Validate() error {
	if !validKinds[a.Kind] {
		return fmt.Errorf("unknown action kind %q", a.Kind)
	}
	hasTarget := a.ElementID != "" || a.Selector != "" || a.X != 0 || a.Y != 0
	switch a.Kind {
	case Click, DoubleClick:
		if !hasTarget {
			return fmt.Errorf("%s needs element_id, selector or x/y", a.Kind)
		}
	case Type, Key:
		if a.Text == "" {
			return fmt.Errorf("%s needs text", a.Kind)
		}
	case Navigate:
		if a.Text == "" {
			return errors.New("navigate needs a URL in text")
		}
	case Drag:
		if !hasTarget || (a.ToX == 0 && a.ToY == 0) {
			return errors.New("drag needs a start target and to_x/to_y")
		}
	}
	return nil
}

// Observation is what the agent sees before choosing the next step.
type Observation struct {
	// Screenshot is a PNG of the current screen.
	Screenshot []byte
	// UITree is the page or window structure as text, with element IDs
	// (DOM / accessibility tree for web, UI Automation or AX tree for desktop).
	UITree string
	URL    string
	Title  string
}

// Step is one completed action and what happened.
type Step struct {
	Action Action
	// Result describes the outcome ("ok", or an error message).
	Result string
}

// Agent chooses the next actions toward a goal.
type Agent interface {
	// Name identifies the backend and model, e.g. "openai:qwen3-vl".
	Name() string
	// Step returns the next actions given the goal, the history so far and
	// the current screen. Returning an Action of kind Done ends exploration.
	Step(ctx context.Context, goal string, history []Step, obs Observation) ([]Action, error)
}

// Asker answers a one-off question as JSON matching schema (a strict JSON
// Schema object). It powers the chat: reading a request for a new video,
// and editing a storyboard from a message.
type Asker interface {
	Ask(ctx context.Context, system, user string, schema map[string]any) (string, error)
}

// ErrNotImplemented is returned by adapters that are not built yet.
var ErrNotImplemented = errors.New("not implemented yet")

// ServiceError is an error response from the model server itself (bad key,
// no credit, unknown model, rate limit), as opposed to a bad answer from the
// model.
type ServiceError struct {
	Status int // HTTP status code
	Err    error
}

func (e *ServiceError) Error() string { return e.Err.Error() }
func (e *ServiceError) Unwrap() error { return e.Err }

// Retryable reports whether trying again later may succeed: rate limits,
// timeouts and server errors. Other 4xx errors (401, 402, 403, 404, 400) will
// fail the same way every time.
func (e *ServiceError) Retryable() bool {
	return e.Status == 408 || e.Status == 429 || e.Status >= 500
}
