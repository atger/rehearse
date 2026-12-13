package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The prompt, answer schema and parser shared by every model adapter, so
// all backends see the same instructions and return the same actions.

// MaxHistory is how many recent steps are sent to the model.
const MaxHistory = 12

// MaxUITree caps the UI tree text sent per step (characters).
const MaxUITree = 24000

// SystemPrompt tells the model its job.
const SystemPrompt = `You operate a software product to plan a short demo video.
Each turn you see the goal, the steps taken so far, a list of UI elements with IDs, and a screenshot.
Return the next 1 to 3 actions as JSON.

Rules:
- Target elements by element_id from the UI list whenever possible; use x/y only when the element is not listed. x/y are pixel coordinates in the screenshot, origin at the top left; set them to 0 when you use element_id.
- For type, include the target field's element_id; the text is typed after clicking it. Use a separate key action with text "Enter" to submit.
- Give every action a short label naming its target, e.g. "New invoice button".
- Write a one-sentence narration for each action, as a friendly product expert speaking to a new user.
- Type realistic sample data, never real personal data.
- For something slow (a download, an install, an app starting), add a wait action whose text is a short piece of text that appears on screen when it's done, such as a line of terminal output, a button or a window title. It waits until that text appears. Leave text empty for a short fixed pause.
- When the goal is fully shown on screen, return a single action of kind "done".`

// ActionsSchema is the JSON schema for the model's answer.
var ActionsSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"actions"},
	"properties": map[string]any{
		"actions": map[string]any{
			"type":     "array",
			"minItems": 1,
			"maxItems": 3,
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"kind", "element_id", "label", "x", "y", "text", "narration"},
				"properties": map[string]any{
					"kind": map[string]any{
						"type": "string",
						"enum": []string{"click", "double_click", "type", "key", "scroll", "navigate", "wait", "done"},
					},
					"element_id": map[string]any{"type": "string"},
					"label":      map[string]any{"type": "string"},
					"x":          map[string]any{"type": "integer"},
					"y":          map[string]any{"type": "integer"},
					"text":       map[string]any{"type": "string"},
					"narration":  map[string]any{"type": "string"},
				},
			},
		},
	},
}

// ComputerNotes tell the model about computer mode (installation videos).
const ComputerNotes = `You are on a freshly installed Linux computer (Ubuntu with the Xfce desktop), as a new user would be. Nothing is installed except Firefox, a file manager and a terminal; the panel at the top has the Applications menu and open windows. Downloads go to ~/Downloads; after clicking a download link, wait for the text "Completed" (Firefox's downloads panel) before using the file. sudo works without a password. To install a downloaded .deb file, open Terminal Emulator from the Applications menu, click into it, and run: sudo apt install -y ~/Downloads/*.deb (the wildcard matches the real file name). After the install command, wait until a line such as "Setting up" appears. If the terminal shows an error, read it and fix the command. Then start the app from the Applications menu or by typing its command in the terminal followed by " &".`

// ParseActions decodes and validates the model's JSON answer.
func ParseActions(content string) ([]Action, error) {
	content = StripFence(content)
	var out struct {
		Actions []Action `json:"actions"`
	}
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return nil, fmt.Errorf("model output is not valid JSON: %w", err)
	}
	if len(out.Actions) == 0 {
		return nil, errors.New("model returned no actions")
	}
	for i := range out.Actions {
		// Models often write "0" for "no element"; IDs start at 1.
		if strings.TrimSpace(out.Actions[i].ElementID) == "0" {
			out.Actions[i].ElementID = ""
		}
	}
	for i, a := range out.Actions {
		if err := a.Validate(); err != nil {
			return nil, fmt.Errorf("action %d: %w", i, err)
		}
	}
	return out.Actions, nil
}

// StripFence removes the Markdown code fence some servers wrap JSON in, even
// in JSON mode.
func StripFence(content string) string {
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	return strings.TrimSpace(content)
}

// UserText describes the goal, recent steps, page and UI elements. The
// screenshot is sent alongside it by each adapter.
func UserText(goal string, history []Step, obs Observation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Goal: %s\n\n", goal)
	if obs.URL != "" || obs.Title != "" {
		fmt.Fprintf(&b, "Current page: %s (%s)\n\n", obs.Title, obs.URL)
	}
	if len(history) > 0 {
		b.WriteString("Steps so far:\n")
		start := max(0, len(history)-MaxHistory)
		for i, s := range history[start:] {
			fmt.Fprintf(&b, "%d. %s %s %s -> %s\n", start+i+1, s.Action.Kind, s.Action.Label, s.Action.Text, s.Result)
		}
		b.WriteString("\n")
	}
	if obs.UITree != "" {
		b.WriteString("UI elements as [element_id] role \"name\" @(x,y screen position):\n")
		b.WriteString(Truncate(obs.UITree, MaxUITree))
		b.WriteString("\n")
	}
	return b.String()
}

// Truncate shortens s to n bytes, marking the cut.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…(truncated)"
}
