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
)

// FormatVersion is the current storyboard file format.
const FormatVersion = 1

// Storyboard is one demo's script.
type Storyboard struct {
	Version int     `yaml:"version"`
	Title   string  `yaml:"title"`
	Goal    string  `yaml:"goal"`
	App     App     `yaml:"app"`
	Options Options `yaml:"options,omitempty"`
	Steps   []Step  `yaml:"steps"`
}

// App is the product being demoed.
type App struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

// Options control recording and rendering.
type Options struct {
	// Aspect is "16:9", "9:16" or "1:1".
	Aspect   string `yaml:"aspect,omitempty"`
	Language string `yaml:"language,omitempty"`
	Voice    string `yaml:"voice,omitempty"`
	Captions bool   `yaml:"captions,omitempty"`
	// PaceMS is the default pause after each step during replay.
	PaceMS int `yaml:"pace_ms,omitempty"`
}

// Step is one action in the script.
type Step struct {
	agent.Action `yaml:",inline"`
	// Blur lists screen regions to blur in this step, as "x,y,w,h".
	Blur []string `yaml:"blur,omitempty"`
	// PauseMS overrides Options.PaceMS for this step.
	PauseMS int `yaml:"pause_ms,omitempty"`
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
	if sb.App.URL == "" {
		errs = append(errs, errors.New("app.url is empty"))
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
