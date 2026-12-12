// Package openai is the Agent adapter for OpenAI-compatible chat servers:
// vLLM, SGLang, Ollama, LM Studio, or any hosted endpoint with the same API.
//
// It sends the goal, recent history, the UI tree and a screenshot, and asks
// for JSON that matches a schema (structured output), so the model cannot
// return badly formed actions.
package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atger/rehearse/internal/agent"
)

// maxHistory is how many recent steps are sent to the model.
const maxHistory = 12

// maxUITree caps the UI tree text sent per step (characters).
const maxUITree = 24000

// Client talks to one OpenAI-compatible server.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

// New returns a Client with a sensible timeout. Local models can be slow.
func New(baseURL, apiKey, model string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		HTTP:    &http.Client{Timeout: 5 * time.Minute},
	}
}

var _ agent.Agent = (*Client)(nil)

// Name identifies the backend and model.
func (c *Client) Name() string { return "openai:" + c.Model }

// ListModels returns the model IDs the server offers. Used by "Test connection".
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	c.auth(req)
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.do(req, &out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// Step asks the model for the next actions.
func (c *Client) Step(ctx context.Context, goal string, history []agent.Step, obs agent.Observation) ([]agent.Action, error) {
	if c.Model == "" {
		return nil, errors.New("no model name configured (set PLANNER_MODEL)")
	}
	body := chatRequest{
		Model: c.Model,
		Messages: []message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userContent(goal, history, obs)},
		},
		ResponseFormat: &responseFormat{
			Type: "json_schema",
			JSONSchema: jsonSchema{
				Name:   "next_actions",
				Strict: true,
				Schema: actionsSchema,
			},
		},
		Temperature: 0,
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)

	var resp chatResponse
	if err := c.do(req, &resp); err != nil {
		return nil, err
	}
	if len(resp.Choices) == 0 {
		return nil, errors.New("model returned no choices")
	}
	return parseActions(resp.Choices[0].Message.Content)
}

func (c *Client) auth(req *http.Request) {
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
}

func (c *Client) do(req *http.Request, out any) error {
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s: %s", req.Method, req.URL.Path, res.Status, truncate(string(data), 300))
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	return nil
}

// parseActions decodes and validates the model's JSON answer.
func parseActions(content string) ([]agent.Action, error) {
	content = strings.TrimSpace(content)
	// Some servers wrap JSON in a Markdown fence even in JSON mode.
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")

	var out struct {
		Actions []agent.Action `json:"actions"`
	}
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return nil, fmt.Errorf("model output is not valid JSON: %w", err)
	}
	if len(out.Actions) == 0 {
		return nil, errors.New("model returned no actions")
	}
	for i, a := range out.Actions {
		if err := a.Validate(); err != nil {
			return nil, fmt.Errorf("action %d: %w", i, err)
		}
	}
	return out.Actions, nil
}

func userContent(goal string, history []agent.Step, obs agent.Observation) []contentPart {
	var b strings.Builder
	fmt.Fprintf(&b, "Goal: %s\n\n", goal)
	if obs.URL != "" || obs.Title != "" {
		fmt.Fprintf(&b, "Current page: %s (%s)\n\n", obs.Title, obs.URL)
	}
	if len(history) > 0 {
		b.WriteString("Steps so far:\n")
		start := max(0, len(history)-maxHistory)
		for i, s := range history[start:] {
			fmt.Fprintf(&b, "%d. %s %s %s -> %s\n", start+i+1, s.Action.Kind, s.Action.Label, s.Action.Text, s.Result)
		}
		b.WriteString("\n")
	}
	if obs.UITree != "" {
		b.WriteString("UI elements (use element_id to target them):\n")
		b.WriteString(truncate(obs.UITree, maxUITree))
		b.WriteString("\n")
	}
	parts := []contentPart{{Type: "text", Text: b.String()}}
	if len(obs.Screenshot) > 0 {
		parts = append(parts, contentPart{
			Type:     "image_url",
			ImageURL: &imageURL{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(obs.Screenshot)},
		})
	}
	return parts
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…(truncated)"
}

const systemPrompt = `You operate a software product to plan a short demo video.
Each turn you see the goal, the steps taken so far, a list of UI elements with IDs, and a screenshot.
Return the next 1 to 3 actions as JSON.

Rules:
- Target elements by element_id from the UI list whenever possible; use x/y pixel coordinates only when the element is not listed.
- Give every action a short label naming its target, e.g. "New invoice button".
- Write a one-sentence narration for each action, as a friendly product expert speaking to a new user.
- Type realistic sample data, never real personal data.
- When the goal is fully shown on screen, return a single action of kind "done".`

// actionsSchema is the JSON schema for the model's answer.
var actionsSchema = map[string]any{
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

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	Temperature    float64         `json:"temperature"`
}

type message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type contentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type responseFormat struct {
	Type       string     `json:"type"`
	JSONSchema jsonSchema `json:"json_schema"`
}

type jsonSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}
