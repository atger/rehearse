package assist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/storyboard"
)

// Edit is a change to a storyboard asked for in the chat.
type Edit struct {
	// Reply is what the assistant says back.
	Reply string `json:"reply"`
	// Title is a new title, or "" to keep it.
	Title string `json:"title"`
	// Narration rewrites narration lines; Step is 1-based.
	Narration []NarrationEdit `json:"narration"`
	// Remove lists 1-based steps to cut from the video.
	Remove []int `json:"remove"`
	// Options changes video settings; empty values keep the current ones.
	Options OptionsEdit `json:"options"`
	// Rehearse is set when the request needs the app operated differently
	// (other clicks, other screens): the agent rehearses Goal again.
	Rehearse bool   `json:"rehearse"`
	Goal     string `json:"goal"`
}

// NarrationEdit replaces one step's narration.
type NarrationEdit struct {
	Step int    `json:"step"`
	Text string `json:"text"`
}

// OptionsEdit changes video options. "" and 0 keep the current value.
type OptionsEdit struct {
	Voice    string  `json:"voice"`
	Captions string  `json:"captions"` // "on", "off" or ""
	Aspect   string  `json:"aspect"`   // "16:9", "9:16", "1:1" or ""
	Zoom     float64 `json:"zoom"`     // 1 (off) to 2
	PaceMS   int     `json:"pace_ms"`  // pause between steps, 300 to 3000
}

const editSystem = `You are the editing assistant of rehearse, which records product demo videos. The user is reviewing a storyboard: numbered steps the agent performs in the app, each with an optional narration line spoken in the video. Turn their message into changes.

You can:
- rewrite narration lines (narration: step number and the full new line; use "" to make a step silent);
- cut steps from the video (remove: step numbers). Never cut a step the later steps depend on (typing into a field the next step submits, for example) unless the user asks for it;
- change the title, voice (a voice name the user gives), captions ("on"/"off"), aspect ("16:9", "9:16", "1:1"), zoom (1 = off, 1.3 subtle, 1.5 normal, 1.8 close) and pace_ms (pause between steps: 400 fast, 800 normal, 1500 relaxed);
- when the user wants the app operated differently (other screens, other data, more or fewer features shown), set rehearse to true and goal to the full new goal; the agent then rehearses again.

Narration is spoken to viewers: short, friendly, present tense, no step numbers. Keep the user's language.
reply: one or two sentences saying what you changed, or answering their question if they asked one. If you can't do what they ask, say so and change nothing.
Leave every field you don't change empty: "" for text, 0 for numbers, [] for lists, false for rehearse.`

// EditSchema is the strict JSON form for an Edit.
var EditSchema = object(map[string]any{
	"reply": str(),
	"title": str(),
	"narration": map[string]any{"type": "array", "items": object(map[string]any{
		"step": map[string]any{"type": "integer"},
		"text": str(),
	})},
	"remove": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
	"options": object(map[string]any{
		"voice":    str(),
		"captions": map[string]any{"type": "string", "enum": []string{"", "on", "off"}},
		"aspect":   map[string]any{"type": "string", "enum": []string{"", "16:9", "9:16", "1:1"}},
		"zoom":     map[string]any{"type": "number"},
		"pace_ms":  map[string]any{"type": "integer"},
	}),
	"rehearse": map[string]any{"type": "boolean"},
	"goal":     str(),
})

// AskEdit asks the model how to change sb for message. history is the
// recent chat, oldest first, for context.
func AskEdit(ctx context.Context, m agent.Asker, sb *storyboard.Storyboard, history []string, message string) (Edit, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Title: %s\nGoal: %s\nOptions: voice=%q captions=%v aspect=%q zoom=%v pace_ms=%d\n\nSteps:\n",
		sb.Title, sb.Goal, sb.Options.Voice, sb.Options.Captions, sb.Options.Aspect, sb.Options.Zoom, sb.Options.PaceMS)
	for i, s := range sb.Steps {
		fmt.Fprintf(&b, "%d. %s", i+1, Describe(s))
		if s.Narration != "" {
			fmt.Fprintf(&b, " — narration: %q", s.Narration)
		}
		b.WriteString("\n")
	}
	if len(history) > 0 {
		b.WriteString("\nEarlier in the chat:\n")
		for _, h := range history {
			b.WriteString(h + "\n")
		}
	}
	b.WriteString("\nUser's message:\n" + message)
	raw, err := m.Ask(ctx, editSystem, b.String(), EditSchema)
	if err != nil {
		return Edit{}, err
	}
	var e Edit
	if err := json.Unmarshal([]byte(agent.StripFence(raw)), &e); err != nil {
		return Edit{}, fmt.Errorf("the model's answer is not valid JSON: %w", err)
	}
	return e, nil
}

// Describe says what a step does, in a few words.
func Describe(s storyboard.Step) string {
	target := s.Label
	if target == "" {
		target = s.Selector
	}
	switch s.Kind {
	case agent.Type:
		return fmt.Sprintf("type %q", s.Text) + into(target)
	case agent.Key:
		return "press " + s.Text
	case agent.Navigate:
		return "open " + s.Text
	case agent.Wait:
		if s.Text != "" {
			return fmt.Sprintf("wait for %q", s.Text)
		}
		return "pause"
	case agent.Done:
		return "end"
	}
	return strings.TrimSpace(strings.ReplaceAll(string(s.Kind), "_", " ") + " " + target)
}

func into(target string) string {
	if target == "" {
		return ""
	}
	return " into " + target
}

// Apply makes the edit's storyboard changes. It returns, for each step
// kept, the index of the step it was (so screenshots follow their steps),
// and a list of the changes in plain words.
func (e Edit) Apply(sb *storyboard.Storyboard) (kept []int, changes []string) {
	if t := strings.TrimSpace(e.Title); t != "" && t != sb.Title {
		sb.Title = t
		changes = append(changes, "Title: "+t)
	}
	for _, n := range e.Narration {
		i := n.Step - 1
		if i < 0 || i >= len(sb.Steps) || sb.Steps[i].Kind == agent.Done {
			continue
		}
		text := strings.TrimSpace(n.Text)
		if text == sb.Steps[i].Narration {
			continue
		}
		sb.Steps[i].Narration = text
		if text == "" {
			changes = append(changes, fmt.Sprintf("Step %d is now silent", n.Step))
		} else {
			changes = append(changes, fmt.Sprintf("Step %d narration: “%s”", n.Step, text))
		}
	}
	o := e.Options
	if v := strings.TrimSpace(o.Voice); v != "" && v != sb.Options.Voice {
		sb.Options.Voice = v
		changes = append(changes, "Voice: "+v)
	}
	switch o.Captions {
	case "on", "off":
		if on := o.Captions == "on"; on != sb.Options.Captions {
			sb.Options.Captions = on
			changes = append(changes, "Captions "+o.Captions)
		}
	}
	switch o.Aspect {
	case "16:9", "9:16", "1:1":
		if o.Aspect != sb.Options.Aspect {
			sb.Options.Aspect = o.Aspect
			changes = append(changes, "Aspect "+o.Aspect)
		}
	}
	if o.Zoom >= 1 && o.Zoom <= 2.5 && o.Zoom != sb.Options.Zoom {
		sb.Options.Zoom = o.Zoom
		changes = append(changes, fmt.Sprintf("Zoom %.1f×", o.Zoom))
	}
	if o.PaceMS >= 200 && o.PaceMS <= 5000 && o.PaceMS != sb.Options.PaceMS {
		sb.Options.PaceMS = o.PaceMS
		changes = append(changes, fmt.Sprintf("Pause between steps: %.1f s", float64(o.PaceMS)/1000))
	}

	cut := map[int]bool{}
	for _, n := range e.Remove {
		if i := n - 1; i >= 0 && i < len(sb.Steps) && sb.Steps[i].Kind != agent.Done {
			cut[i] = true
		}
	}
	steps := sb.Steps[:0:0]
	for i, s := range sb.Steps {
		if cut[i] {
			changes = append(changes, fmt.Sprintf("Cut step %d (%s)", i+1, Describe(s)))
			continue
		}
		steps = append(steps, s)
		kept = append(kept, i)
	}
	sb.Steps = steps
	return kept, changes
}
