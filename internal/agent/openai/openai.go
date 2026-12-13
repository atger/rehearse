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
			{Role: "system", Content: agent.SystemPrompt},
			{Role: "user", Content: userContent(goal, history, obs)},
		},
		ResponseFormat: &responseFormat{
			Type: "json_schema",
			JSONSchema: jsonSchema{
				Name:   "next_actions",
				Strict: true,
				Schema: agent.ActionsSchema,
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
	return agent.ParseActions(resp.Choices[0].Message.Content)
}

// Ask sends one text question and returns the JSON answer.
func (c *Client) Ask(ctx context.Context, system, user string, schema map[string]any) (string, error) {
	if c.Model == "" {
		return "", errors.New("no model name configured (set PLANNER_MODEL)")
	}
	body := chatRequest{
		Model:    c.Model,
		Messages: []message{{Role: "system", Content: system}, {Role: "user", Content: user}},
		ResponseFormat: &responseFormat{
			Type:       "json_schema",
			JSONSchema: jsonSchema{Name: "answer", Strict: true, Schema: schema},
		},
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)
	var resp chatResponse
	if err := c.do(req, &resp); err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("model returned no choices")
	}
	return agent.StripFence(resp.Choices[0].Message.Content), nil
}

func userContent(goal string, history []agent.Step, obs agent.Observation) []contentPart {
	parts := []contentPart{{Type: "text", Text: agent.UserText(goal, history, obs)}}
	if len(obs.Screenshot) > 0 {
		parts = append(parts, contentPart{
			Type:     "image_url",
			ImageURL: &imageURL{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(obs.Screenshot)},
		})
	}
	return parts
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
		return &agent.ServiceError{Status: res.StatusCode, Err: fmt.Errorf("%s %s: %s: %s", req.Method, req.URL.Path, res.Status, agent.Truncate(string(data), 300))}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	return nil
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
