// Package gemini is the Agent adapter for Google's Gemini models.
//
// It uses Gemini's OpenAI-compatible endpoint with the shared prompt and
// JSON-schema answer format, so Gemini returns the same actions as every
// other backend. (Gemini's own computer-use tool uses normalised
// coordinates and a different result format; the shared format keeps one
// code path for all models.)
package gemini

import (
	"context"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/agent/openai"
)

// BaseURL is Gemini's OpenAI-compatible API.
const BaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"

// Client is the Gemini adapter.
type Client struct {
	*openai.Client
}

var _ agent.Agent = (*Client)(nil)

// New returns a Gemini adapter for model.
func New(apiKey, model string) *Client {
	return &Client{Client: openai.New(BaseURL, apiKey, model)}
}

// Name identifies the backend and model.
func (c *Client) Name() string { return "gemini:" + c.Model }

// ListModels returns the models the key can use. Used by "Test connection".
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	return c.Client.ListModels(ctx)
}
