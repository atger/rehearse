// Package claude will be the Agent adapter for Anthropic's Claude models.
//
// Plan (see docs/architecture.md):
//   - Use the official Go SDK (github.com/anthropics/anthropic-sdk-go).
//   - Web apps: the browser use toolset ({"type": "browser_toolset_20260801"}).
//     Desktop apps: the computer use toolset ({"type": "computer_toolset_20260801"}).
//     Both run client-side: rehearse executes each call in the sandbox.
//   - Each member tool call (navigate, left_click, type, screenshot, ...) is
//     translated into an agent.Action; every tool_result echoes toolset_name.
//   - Adaptive thinking, prompt caching, and handling of the "refusal" stop reason.
//
// Until then, Step returns agent.ErrNotImplemented and the setup page tells
// the user to use an OpenAI-compatible server.
package claude

import (
	"context"
	"fmt"

	"github.com/atger/rehearse/internal/agent"
)

// Client is the Claude adapter.
type Client struct {
	APIKey string
	Model  string
}

var _ agent.Agent = (*Client)(nil)

// New returns a Claude adapter for model.
func New(apiKey, model string) *Client { return &Client{APIKey: apiKey, Model: model} }

// Name identifies the backend and model.
func (c *Client) Name() string { return "anthropic:" + c.Model }

// Step is not implemented yet.
func (c *Client) Step(context.Context, string, []agent.Step, agent.Observation) ([]agent.Action, error) {
	return nil, fmt.Errorf("claude adapter: %w", agent.ErrNotImplemented)
}
