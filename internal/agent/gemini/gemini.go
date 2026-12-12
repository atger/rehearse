// Package gemini will be the Agent adapter for Google's Gemini models: the
// Gemini computer-use model where the account has access, otherwise vision
// plus function calling. Planned for v0.2.
package gemini

import (
	"context"
	"fmt"

	"github.com/atger/rehearse/internal/agent"
)

// Client is the Gemini adapter.
type Client struct {
	APIKey string
	Model  string
}

var _ agent.Agent = (*Client)(nil)

// New returns a Gemini adapter for model.
func New(apiKey, model string) *Client { return &Client{APIKey: apiKey, Model: model} }

// Name identifies the backend and model.
func (c *Client) Name() string { return "gemini:" + c.Model }

// Step is not implemented yet.
func (c *Client) Step(context.Context, string, []agent.Step, agent.Observation) ([]agent.Action, error) {
	return nil, fmt.Errorf("gemini adapter: %w", agent.ErrNotImplemented)
}
