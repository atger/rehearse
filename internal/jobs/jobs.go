// Package jobs runs each demo through its pipeline in the background:
// rehearsal, then (after the user approves the storyboard) narration,
// recording and rendering. One demo runs at a time, because there is one
// sandbox.
package jobs

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/rehearsal"
	"github.com/atger/rehearse/internal/render"
	"github.com/atger/rehearse/internal/replay"
	"github.com/atger/rehearse/internal/sandbox"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/storyboard"
	"github.com/atger/rehearse/internal/tts"
)

// Deps are what the worker needs. Planner and Speech are functions because
// model settings can change while rehearse runs.
type Deps struct {
	Store   *store.Store
	Sandbox *sandbox.Client
	// WindowsSandbox runs Windows apps; nil when it isn't set up.
	WindowsSandbox *sandbox.Client
	DataDir        string
	RecordingsDir  string
	Log            *slog.Logger
	// Planner returns the agent to use, or an error explaining why there is none.
	Planner func(ctx context.Context) (agent.Agent, error)
	// Speech returns the narration client, or nil when narration is off.
	Speech func(ctx context.Context) *tts.Client
}

// Worker processes queued demos.
type Worker struct {
	Deps
	wake chan struct{}
}

// New returns a Worker.
func New(d Deps) *Worker { return &Worker{Deps: d, wake: make(chan struct{}, 1)} }

// Wake tells the worker there may be new work.
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// DemoDir is where a demo's files live.
func DemoDir(dataDir string, id int64) string {
	return filepath.Join(dataDir, "demos", fmt.Sprint(id))
}

// ShotPath is the screenshot taken before storyboard step i (zero-based).
func ShotPath(dataDir string, id int64, i int) string {
	return filepath.Join(DemoDir(dataDir, id), "shots", fmt.Sprintf("%03d.png", i+1))
}

// Run processes demos until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	if err := w.Store.RecoverInterrupted(ctx); err != nil {
		w.Log.Error("recovering interrupted demos", "err", err)
	}
	queues := []struct {
		from, to string
		run      func(context.Context, store.Demo) error
	}{
		{store.StatusRenderQueued, store.StatusRendering, w.rerender},
		{store.StatusRecordQueued, store.StatusRecording, w.record},
		{store.StatusQueued, store.StatusExploring, w.explore},
	}
	for {
		worked := false
		for _, q := range queues {
			d, ok, err := w.Store.ClaimNext(ctx, q.from, q.to)
			if err != nil {
				if ctx.Err() == nil {
					w.Log.Error("claiming work", "err", err)
				}
				break
			}
			if !ok {
				continue
			}
			worked = true
			w.Log.Info("demo started", "demo", d.ID, "stage", q.to)
			if err := q.run(ctx, d); err != nil {
				if ctx.Err() != nil {
					return // shutting down: the demo is requeued on next start
				}
				w.fail(d.ID, err)
			} else {
				w.report(d.ID)
			}
			break
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-time.After(5 * time.Second):
		}
	}
}

// fail marks a demo failed with a message the user can act on.
func (w *Worker) fail(id int64, err error) {
	w.Log.Warn("demo failed", "demo", id, "err", err)
	ctx := context.Background()
	d, getErr := w.Store.GetDemo(ctx, id)
	if getErr != nil {
		return
	}
	d.Status, d.Error, d.Progress = store.StatusFailed, err.Error(), ""
	w.Store.UpdateDemo(ctx, d)
	w.Store.AddMessage(ctx, store.Message{DemoID: id, Role: "assistant", Text: "That failed: " + err.Error()})
}

// report tells the demo's chat how a finished stage went.
func (w *Worker) report(id int64) {
	ctx := context.Background()
	d, err := w.Store.GetDemo(ctx, id)
	if err != nil {
		return
	}
	var text string
	switch d.Status {
	case store.StatusNeedsReview:
		n := 0
		if sb, err := storyboard.Load(d.StoryboardPath); err == nil {
			n = len(sb.Steps) - 1 // without the closing "done"
		}
		text = fmt.Sprintf("Rehearsed: %d steps. Check the storyboard, then press Approve and record, or tell me what to change.", n)
		if d.Error != "" {
			text += " Note: " + d.Error
		}
	case store.StatusReady:
		text = "The video is ready. Ask me for changes, or download it."
	default:
		return
	}
	w.Store.AddMessage(ctx, store.Message{DemoID: id, Role: "assistant", Text: text})
}

func (w *Worker) progress(id int64, format string, args ...any) {
	w.Store.SetProgress(context.Background(), id, fmt.Sprintf(format, args...))
}

// sandboxFor returns the sandbox that runs apps of this kind.
func (w *Worker) sandboxFor(kind string) (*sandbox.Client, error) {
	if kind != "windows" {
		return w.Sandbox, nil
	}
	if w.WindowsSandbox == nil {
		return nil, errors.New("Windows apps need the Windows sandbox: start it with the windows profile and set WINDOWS_SANDBOX_URL (see docs/windows.md)")
	}
	return w.WindowsSandbox, nil
}

// waitForSandbox waits for the sandbox to answer (it may be starting; the
// Windows VM can take minutes to boot).
func (w *Worker) waitForSandbox(ctx context.Context, id int64, box *sandbox.Client) (sandbox.Health, error) {
	wait := 90 * time.Second
	if box == w.WindowsSandbox {
		wait = 10 * time.Minute
	}
	deadline := time.Now().Add(wait)
	for {
		h, err := box.Health(ctx)
		if err == nil {
			return h, nil
		}
		if time.Now().After(deadline) {
			return h, fmt.Errorf("the sandbox is not reachable (is the sandbox container running?): %w", err)
		}
		w.progress(id, "Waiting for the sandbox to start")
		select {
		case <-ctx.Done():
			return h, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// explore rehearses the goal and saves a storyboard for review.
func (w *Worker) explore(ctx context.Context, d store.Demo) (err error) {
	app, err := w.Store.GetApp(ctx, d.AppID)
	if err != nil {
		return err
	}
	ag, err := w.Planner(ctx)
	if err != nil {
		return fmt.Errorf("no model is configured: %w", err)
	}
	jobID, _ := w.Store.StartJob(ctx, d.ID, "explore", ag.Name())
	defer func() { w.Store.FinishJob(context.Background(), jobID, err) }()
	d.ModelUsed = ag.Name()

	goal := d.Goal
	if app.Kind == "computer" {
		goal += "\n" + agent.ComputerNotes
	}
	if app.SetupNotes != "" {
		goal += "\nNotes about this app: " + app.SetupNotes
	}
	box, err := w.sandboxFor(app.Kind)
	if err != nil {
		return err
	}
	if _, err := w.waitForSandbox(ctx, d.ID, box); err != nil {
		return err
	}
	sbApp := storyboard.App{Name: app.Name, Kind: app.Kind, URL: app.URL, Launch: app.Launch}
	w.progress(d.ID, "Opening %s", cmp.Or(app.URL, app.Launch))
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	defer box.Close(context.Background())
	res, runErr := rehearsal.Run(runCtx, ag, box, goal, sbApp.Sandbox(), rehearsal.Options{
		OnStep: func(p rehearsal.Progress) {
			label := strings.TrimSpace(string(p.Action.Kind) + " " + p.Action.Label)
			if p.Kept {
				w.progress(d.ID, "Turn %d: %s", p.Turn, label)
			} else {
				w.progress(d.ID, "Turn %d: %s (%s, trying something else)", p.Turn, label, p.Result)
			}
		},
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(res.Steps) == 0 {
		if runErr == nil {
			runErr = errors.New("the agent finished without taking any steps")
		}
		return fmt.Errorf("rehearsal: %w", runErr)
	}

	dir := DemoDir(w.DataDir, d.ID)
	os.RemoveAll(filepath.Join(dir, "shots"))
	if err := os.MkdirAll(filepath.Join(dir, "shots"), 0o755); err != nil {
		return err
	}
	for i, shot := range res.Shots {
		if len(shot) > 0 {
			os.WriteFile(ShotPath(w.DataDir, d.ID, i), shot, 0o644)
		}
	}
	sb := &storyboard.Storyboard{
		Version: storyboard.FormatVersion,
		Title:   title(d.Goal),
		Goal:    d.Goal,
		App:     sbApp,
		Options: storyboard.Options{Aspect: "16:9", Captions: true, PaceMS: 800},
		Steps:   append(res.Steps, storyboard.Step{Action: agent.Action{Kind: agent.Done}}),
	}
	path := filepath.Join(dir, "storyboard.yaml")
	if err := sb.Save(path); err != nil {
		return err
	}
	d.Status, d.StoryboardPath, d.Progress, d.Error = store.StatusNeedsReview, path, "", ""
	switch {
	case runErr != nil:
		d.Error = "The rehearsal stopped early (" + runErr.Error() + "). Review the steps it found, edit or add steps, then approve."
	case !res.Finished:
		d.Error = fmt.Sprintf("The agent used all %d turns without saying it was done. Check the last steps before approving.", res.Turns)
	}
	return w.Store.UpdateDemo(ctx, d)
}

// title makes a short title from the goal.
func title(goal string) string {
	goal = strings.TrimSpace(strings.Split(goal, "\n")[0])
	goal = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(goal, "Show how to "), "show how to "), ".")
	if goal == "" {
		return "Demo"
	}
	if r := []rune(goal); len(r) > 80 {
		goal = string(r[:80]) + "…"
	}
	return strings.ToUpper(goal[:1]) + goal[1:]
}

// narrationClip is one narration line's audio.
type narrationClip struct {
	Path string        `json:"path"`
	Dur  time.Duration `json:"dur"`
}

// narrate makes (or reuses) audio for every step's narration. Without a
// speech server it returns estimated durations only, for captions.
func (w *Worker) narrate(ctx context.Context, d store.Demo, sb *storyboard.Storyboard) ([]narrationClip, error) {
	clips := make([]narrationClip, len(sb.Steps))
	speech := w.Speech(ctx)
	dir := filepath.Join(DemoDir(w.DataDir, d.ID), "narration")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for i, step := range sb.Steps {
		text := strings.TrimSpace(step.Narration)
		if text == "" {
			continue
		}
		if speech == nil {
			// About 2.7 words per second of speech.
			clips[i].Dur = time.Duration(len(strings.Fields(text))) * 370 * time.Millisecond
			continue
		}
		sum := sha256.Sum256([]byte(speech.VoiceFor(sb.Options.Voice) + "\x00" + speech.Model + "\x00" + text))
		path := filepath.Join(dir, hex.EncodeToString(sum[:8])+".wav")
		audio, err := os.ReadFile(path)
		if err != nil {
			w.progress(d.ID, "Narrating step %d of %d", i+1, len(sb.Steps))
			if audio, err = speech.Speak(ctx, text, sb.Options.Voice); err != nil {
				return nil, fmt.Errorf("narration for step %d: %w", i+1, err)
			}
			if err := os.WriteFile(path, audio, 0o644); err != nil {
				return nil, err
			}
		}
		dur, err := tts.WAVDuration(audio)
		if err != nil {
			return nil, err
		}
		clips[i] = narrationClip{Path: path, Dur: dur}
	}
	return clips, nil
}

// takeFile is saved next to the video so it can be re-rendered after
// edits without recording again.
type takeFile struct {
	Take      replay.Take     `json:"take"`
	Narration []narrationClip `json:"narration"`
	ScreenW   int             `json:"screen_w"`
	ScreenH   int             `json:"screen_h"`
	// Recording is the local copy of a recording that isn't in the shared
	// recordings volume (Windows); empty otherwise.
	Recording string `json:"recording,omitempty"`
}

// record narrates, records and renders an approved storyboard.
func (w *Worker) record(ctx context.Context, d store.Demo) (err error) {
	sb, err := storyboard.Load(d.StoryboardPath)
	if err != nil {
		return err
	}
	if len(sb.Steps) == 0 {
		return errors.New("the storyboard has no steps")
	}
	jobID, _ := w.Store.StartJob(ctx, d.ID, "record", "")
	defer func() { w.Store.FinishJob(context.Background(), jobID, err) }()

	clips, err := w.narrate(ctx, d, sb)
	if err != nil {
		return err
	}
	durs := make([]time.Duration, len(clips))
	for i, c := range clips {
		durs[i] = c.Dur
	}
	box, err := w.sandboxFor(sb.App.Kind)
	if err != nil {
		return err
	}
	health, err := w.waitForSandbox(ctx, d.ID, box)
	if err != nil {
		return err
	}
	sw, sh := health.ScreenSize()

	defer box.Close(context.Background())
	opts := replay.Options{Narration: durs, OnStep: func(i int) {
		w.progress(d.ID, "Recording step %d of %d", i+1, len(sb.Steps))
	}}
	take, err := replay.Record(ctx, box, sb, opts)
	var stepErr *replay.StepError
	if errors.As(err, &stepErr) {
		// The app changed since the rehearsal. Repair the storyboard, then
		// record again from the start.
		w.progress(d.ID, "Step %d no longer matches the app; asking the agent to fix it", stepErr.Step+1)
		ag, _ := w.Planner(ctx)
		n, repErr := replay.Repair(ctx, box, ag, sb, func(i int, a agent.Action) {
			w.progress(d.ID, "Fixed step %d: %s", i+1, a.Label)
		})
		if repErr != nil {
			return fmt.Errorf("%v; repair failed: %w", err, repErr)
		}
		if n > 0 {
			if err := sb.Save(d.StoryboardPath); err != nil {
				return err
			}
		}
		take, err = replay.Record(ctx, box, sb, opts)
	}
	if err != nil {
		return fmt.Errorf("recording: %w", err)
	}
	tf := takeFile{Take: take, Narration: clips, ScreenW: sw, ScreenH: sh}
	if _, err := os.Stat(filepath.Join(w.RecordingsDir, take.File)); err != nil {
		// Not in the shared volume (the Windows VM): download it.
		w.progress(d.ID, "Copying the recording from the sandbox")
		tf.Recording = filepath.Join(DemoDir(w.DataDir, d.ID), "recording.mp4")
		if err := box.FetchRecording(ctx, take.File, tf.Recording); err != nil {
			return err
		}
	}
	data, _ := json.MarshalIndent(tf, "", "  ")
	if err := os.WriteFile(filepath.Join(DemoDir(w.DataDir, d.ID), "take.json"), data, 0o644); err != nil {
		return err
	}
	if _, err := w.Store.Transition(ctx, d.ID, store.StatusRendering, store.StatusRecording); err != nil {
		return err
	}
	return w.renderTake(ctx, d, sb, tf)
}

// rerender renders the last take again with the current storyboard
// options and narration (after edits that don't need a new recording).
func (w *Worker) rerender(ctx context.Context, d store.Demo) error {
	sb, err := storyboard.Load(d.StoryboardPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(DemoDir(w.DataDir, d.ID), "take.json"))
	if err != nil {
		return errors.New("there is no recording to re-render; approve the storyboard to record one")
	}
	var tf takeFile
	if err := json.Unmarshal(data, &tf); err != nil {
		return err
	}
	if tf.Narration, err = w.narrate(ctx, d, sb); err != nil {
		return err
	}
	return w.renderTake(ctx, d, sb, tf)
}

// renderTake makes the final video from a take.
func (w *Worker) renderTake(ctx context.Context, d store.Demo, sb *storyboard.Storyboard, tf takeFile) (err error) {
	jobID, _ := w.Store.StartJob(ctx, d.ID, "render", "")
	defer func() { w.Store.FinishJob(context.Background(), jobID, err) }()
	w.progress(d.ID, "Rendering the video")

	spec := render.Spec{
		Input:      cmp.Or(tf.Recording, filepath.Join(w.RecordingsDir, tf.Take.File)),
		Output:     filepath.Join(DemoDir(w.DataDir, d.ID), "video.mp4"),
		ScreenW:    tf.ScreenW,
		ScreenH:    tf.ScreenH,
		Aspect:     sb.Options.Aspect,
		Zoom:       sb.Options.Zoom,
		Captions:   sb.Options.Captions,
		DurationMS: tf.Take.DurationMS,
		WorkDir:    filepath.Join(DemoDir(w.DataDir, d.ID), "render"),
	}
	if spec.Zoom == 0 {
		spec.Zoom = 1.5
	}
	for _, e := range tf.Take.Events {
		spec.Events = append(spec.Events, render.Event{
			AtMS: e.AtMS, EndMS: e.EndMS, ClickMS: e.ClickMS, X: e.X, Y: e.Y,
			Point: hasPoint(e.Action) && (e.X != 0 || e.Y != 0),
		})
		// Narration comes from the current storyboard, so edited lines are used.
		if e.Step < len(sb.Steps) && e.Step < len(tf.Narration) {
			text := strings.TrimSpace(sb.Steps[e.Step].Narration)
			c := tf.Narration[e.Step]
			if text != "" {
				spec.Clips = append(spec.Clips, render.Clip{Path: c.Path, AtMS: e.AtMS, Text: text, DurMS: int(c.Dur.Milliseconds())})
			}
		}
	}
	if err := render.Run(ctx, spec); err != nil {
		return err
	}
	d, err = w.Store.GetDemo(ctx, d.ID)
	if err != nil {
		return err
	}
	d.Status, d.VideoPath, d.Progress, d.Error = store.StatusReady, spec.Output, "", ""
	for i := 0; i+1 < len(spec.Clips); i++ {
		if c := spec.Clips[i]; c.Path != "" && c.AtMS+c.DurMS > spec.Clips[i+1].AtMS+150 {
			d.Error = "Some narration lines are longer than the pause recorded for them, so they overlap. Record again to give each line room."
			break
		}
	}
	return w.Store.UpdateDemo(ctx, d)
}

// hasPoint reports whether the camera should zoom toward an action.
func hasPoint(a agent.Action) bool {
	switch a.Kind {
	case agent.Click, agent.DoubleClick, agent.Type, agent.Drag:
		return true
	}
	return false
}
