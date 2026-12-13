// Package storyboard reads and writes storyboard files.
//
// A storyboard is the script the agent worked out during rehearsal and the
// user approved. It is plain YAML so people can read it, edit it, and keep it
// in git ("demos as code"). Recording replays it without calling any model.
package storyboard

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"go.yaml.in/yaml/v3"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/sandbox"
)

// FormatVersion is the current storyboard file format.
const FormatVersion = 1

// Storyboard is one demo's script.
type Storyboard struct {
	Version int     `json:"version" yaml:"version"`
	Title   string  `json:"title" yaml:"title"`
	Goal    string  `json:"goal" yaml:"goal"`
	App     App     `json:"app" yaml:"app"`
	Options Options `json:"options,omitempty" yaml:"options,omitempty"`
	Steps   []Step  `json:"steps" yaml:"steps"`
}

// App is the product being demoed.
type App struct {
	Name string `json:"name" yaml:"name"`
	// Kind is "web" (the default), "desktop" (Linux) or "windows".
	Kind string `json:"kind,omitempty" yaml:"kind,omitempty"`
	// URL is the web app's address, or a desktop app's download URL.
	URL string `json:"url,omitempty" yaml:"url,omitempty"`
	// Launch is the program to run for a desktop app, if rehearse can't
	// tell from the download (or the app is already in the sandbox).
	Launch string `json:"launch,omitempty" yaml:"launch,omitempty"`
}

// Sandbox returns what the sandbox needs to open the app.
func (a App) Sandbox() sandbox.App {
	kind := a.Kind
	if kind == "windows" {
		kind = "desktop" // a desktop app, in the Windows sandbox
	}
	return sandbox.App{Kind: kind, URL: a.URL, Launch: a.Launch}
}

// Options control recording and rendering.
type Options struct {
	// Aspect is "16:9", "9:16" or "1:1".
	Aspect   string `json:"aspect,omitempty" yaml:"aspect,omitempty"`
	Language string `json:"language,omitempty" yaml:"language,omitempty"`
	Voice    string `json:"voice,omitempty" yaml:"voice,omitempty"`
	Captions bool   `json:"captions,omitempty" yaml:"captions,omitempty"`
	// PaceMS is the default pause after each step during replay.
	PaceMS int `json:"pace_ms,omitempty" yaml:"pace_ms,omitempty"`
	// Zoom is how far the camera zooms toward each action: 0 means the
	// default (1.5), 1 turns zoom off.
	Zoom float64 `json:"zoom,omitempty" yaml:"zoom,omitempty"`
}

// Step is one action in the script.
type Step struct {
	agent.Action `yaml:",inline"`
	// Blur lists screen regions to blur in this step, as "x,y,w,h".
	Blur []string `json:"blur,omitempty" yaml:"blur,omitempty"`
	// PauseMS overrides Options.PaceMS for this step.
	PauseMS int `json:"pause_ms,omitempty" yaml:"pause_ms,omitempty"`
}

// Parse decodes and validates a storyboard. Unknown fields are rejected so
// typos are caught early.
func Parse(data []byte) (*Storyboard, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var sb Storyboard
	if err := dec.Decode(&sb); err != nil {
		return nil, fmt.Errorf("parsing storyboard: %w", err)
	}
	if err := sb.Validate(); err != nil {
		return nil, err
	}
	return &sb, nil
}

// Load reads a storyboard file.
func Load(path string) (*Storyboard, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Marshal encodes a storyboard as YAML.
func (sb *Storyboard) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(sb); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Save writes a storyboard file atomically.
func (sb *Storyboard) Save(path string) error {
	data, err := sb.Marshal()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate checks the storyboard and every step.
func (sb *Storyboard) Validate() error {
	var errs []error
	if sb.Version != FormatVersion {
		errs = append(errs, fmt.Errorf("version is %d, want %d", sb.Version, FormatVersion))
	}
	if sb.Goal == "" {
		errs = append(errs, errors.New("goal is empty"))
	}
	switch sb.App.Kind {
	case "", "web":
		if sb.App.URL == "" {
			errs = append(errs, errors.New("app.url is empty"))
		}
	case "desktop", "windows":
		if sb.App.URL == "" && sb.App.Launch == "" {
			errs = append(errs, errors.New("a desktop app needs app.url (a download) or app.launch"))
		}
	case "computer":
		// The start page is optional: the agent may begin at the desktop.
	default:
		errs = append(errs, fmt.Errorf("app.kind %q: use web, desktop, computer or windows", sb.App.Kind))
	}
	if sb.Options.Zoom != 0 && (sb.Options.Zoom < 1 || sb.Options.Zoom > 3) {
		errs = append(errs, fmt.Errorf("options.zoom %v must be between 1 and 3", sb.Options.Zoom))
	}
	switch sb.Options.Aspect {
	case "", "16:9", "9:16", "1:1":
	default:
		errs = append(errs, fmt.Errorf("options.aspect %q is not one of 16:9, 9:16, 1:1", sb.Options.Aspect))
	}
	for i, s := range sb.Steps {
		if err := s.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("step %d: %w", i+1, err))
		}
	}
	return errors.Join(errs...)
}
