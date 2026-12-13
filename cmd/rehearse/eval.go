package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/models"
	"github.com/atger/rehearse/internal/rehearsal"
	"github.com/atger/rehearse/internal/sandbox"
	"github.com/atger/rehearse/internal/settings"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/storyboard"
)

// flow is one eval case (evals/flows/*.yaml).
type flow struct {
	Name string         `yaml:"name"`
	Goal string         `yaml:"goal"`
	App  storyboard.App `yaml:"app"`
	// Notes are passed to the agent like an app's setup notes.
	Notes string `yaml:"notes"`
	// ReferenceSteps is the length of a good path, to compare against.
	ReferenceSteps int `yaml:"reference_steps"`
	// Expect lists text that must appear on the final screen (in the UI
	// element list, page title or URL) for the flow to pass.
	Expect []string `yaml:"expect"`
}

type evalResult struct {
	Flow        string  `json:"flow"`
	Model       string  `json:"model"`
	Passed      bool    `json:"passed"`
	Finished    bool    `json:"finished"`
	Steps       int     `json:"steps"`
	Reference   int     `json:"reference_steps"`
	Turns       int     `json:"turns"`
	Failures    int     `json:"failed_actions"`
	Seconds     float64 `json:"seconds"`
	TurnSeconds float64 `json:"seconds_per_turn"`
	Missing     string  `json:"missing,omitempty"`
	Error       string  `json:"error,omitempty"`
}

// timedAgent measures how long the model takes per turn.
type timedAgent struct {
	agent.Agent
	total time.Duration
	calls int
}

func (t *timedAgent) Step(ctx context.Context, goal string, h []agent.Step, o agent.Observation) ([]agent.Action, error) {
	start := time.Now()
	defer func() { t.total += time.Since(start); t.calls++ }()
	return t.Agent.Step(ctx, goal, h, o)
}

// evalCmd rehearses each flow with the configured model and reports how
// well it did. It talks to the sandbox directly, so run it where the
// sandbox is reachable, e.g. inside the app container:
//
//	docker compose run --rm -v "$PWD/evals:/evals:ro" app eval /evals/flows
func evalCmd(args []string) error {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	model := fs.String("model", "", "model name to use instead of the configured one (same server)")
	out := fs.String("o", "", "also write the results as JSON to this file")
	only := fs.String("run", "", "only run flows whose name contains this")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: rehearse eval [-model NAME] [-o results.json] FLOW.yaml|DIR ...")
		fs.PrintDefaults()
	}
	fs.Parse(reorderFlags(args, fs))
	if fs.NArg() == 0 {
		fs.Usage()
		os.Exit(2)
	}
	flows, err := loadFlows(fs.Args())
	if err != nil {
		return err
	}

	ctx, cancel := cliContext(6 * time.Hour)
	defer cancel()
	cfg := config.Load()
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	set, err := settings.Open(st, cfg)
	if err != nil {
		return err
	}
	backend := set.Planner(ctx)
	if *model != "" {
		backend.Model = *model
	}
	box := sandbox.New(cfg.SandboxURL)
	if _, err := box.Health(ctx); err != nil {
		return fmt.Errorf("the sandbox is not reachable at %s: %w", cfg.SandboxURL, err)
	}

	var results []evalResult
	for _, f := range flows {
		if *only != "" && !strings.Contains(f.Name, *only) {
			continue
		}
		ag, err := models.New(backend)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "%s: %s\n", f.Name, f.Goal)
		r := runFlow(ctx, ag, box, f)
		results = append(results, r)
		verdict := "PASS"
		if !r.Passed {
			verdict = "FAIL " + strings.TrimSpace(r.Missing+" "+r.Error)
		}
		fmt.Fprintf(os.Stderr, "  %s (%d steps, %d turns, %.0fs)\n", verdict, r.Steps, r.Turns, r.Seconds)
		if ctx.Err() != nil {
			break
		}
	}
	fmt.Println(evalTable(results))
	if *out != "" {
		data, _ := json.MarshalIndent(results, "", "  ")
		if err := os.WriteFile(*out, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func runFlow(ctx context.Context, ag agent.Agent, box *sandbox.Client, f flow) evalResult {
	r := evalResult{Flow: f.Name, Model: ag.Name(), Reference: f.ReferenceSteps}
	timed := &timedAgent{Agent: ag}
	goal := f.Goal
	if f.App.Kind == "computer" {
		goal += "\n" + agent.ComputerNotes
	}
	if f.Notes != "" {
		goal += "\nNotes about this app: " + f.Notes
	}
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	defer box.Close(context.Background())
	res, err := rehearsal.Run(runCtx, timed, box, goal, f.App.Sandbox(), rehearsal.Options{
		OnStep: func(p rehearsal.Progress) {
			if !p.Kept {
				r.Failures++
			}
		},
	})
	r.Seconds = time.Since(start).Seconds()
	r.Steps, r.Turns, r.Finished = len(res.Steps), res.Turns, res.Finished
	if timed.calls > 0 {
		r.TurnSeconds = timed.total.Seconds() / float64(timed.calls)
	}
	if err != nil && !errors.Is(err, rehearsal.ErrGaveUp) {
		r.Error = err.Error()
		return r
	}
	obs, err := box.Observe(ctx)
	if err != nil {
		r.Error = "observing the final screen: " + err.Error()
		return r
	}
	screen := obs.UITree + "\n" + obs.Title + "\n" + obs.URL
	var missing []string
	for _, want := range f.Expect {
		if !strings.Contains(screen, want) {
			missing = append(missing, fmt.Sprintf("%q", want))
		}
	}
	if len(missing) > 0 {
		r.Missing = "missing " + strings.Join(missing, ", ")
	}
	r.Passed = len(missing) == 0
	return r
}

func loadFlows(paths []string) ([]flow, error) {
	var files []string
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			files = append(files, p)
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(p, "*.yaml"))
		for _, m := range matches {
			if !strings.HasPrefix(filepath.Base(m), ".") { // e.g. macOS "._" files
				files = append(files, m)
			}
		}
	}
	sort.Strings(files)
	var flows []flow
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var f flow
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if f.Name == "" {
			f.Name = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		}
		if f.Goal == "" || (f.App.URL == "" && f.App.Launch == "") || len(f.Expect) == 0 {
			return nil, fmt.Errorf("%s: goal, app.url and expect are required", file)
		}
		flows = append(flows, f)
	}
	if len(flows) == 0 {
		return nil, errors.New("no flows found")
	}
	return flows, nil
}

// evalTable formats results as a Markdown table with a summary line.
func evalTable(results []evalResult) string {
	var b strings.Builder
	b.WriteString("| Flow | Result | Steps (reference) | Turns | Failed actions | s/turn |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	passed := 0
	for _, r := range results {
		res := "pass"
		if r.Passed {
			passed++
		} else {
			res = "fail"
		}
		fmt.Fprintf(&b, "| %s | %s | %d (%d) | %d | %d | %.1f |\n", r.Flow, res, r.Steps, r.Reference, r.Turns, r.Failures, r.TurnSeconds)
	}
	model := ""
	if len(results) > 0 {
		model = results[0].Model
	}
	fmt.Fprintf(&b, "\n%s: %d of %d flows passed\n", model, passed, len(results))
	return b.String()
}
