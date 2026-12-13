// Package claude is the Agent adapter for Anthropic's Claude models, using
// the official Go SDK.
//
// Claude gets the same prompt, screenshot and UI element list as the other
// backends and answers by calling one tool, next_actions, whose input is the
// shared action schema. Screenshots are sent at full size: 1920x1080 is
// within the high-resolution image limit of Claude Opus 4.7 and later, so
// the pixel coordinates Claude returns match the screen.
package claude

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/atger/rehearse/internal/agent"
)

const toolName = "next_actions"

// fallbackModels can use server-side refusal fallbacks ("default" routing).
var fallbackModels = map[string]bool{
	"claude-fable-5-2": true, "claude-fable-5-1": true,
	"claude-opus-5-5": true, "claude-opus-5": true, "claude-sonnet-5-5": true,
}

// Client is the Claude adapter.
type Client struct {
	APIKey string
	Model  string
	api    anthropic.Client
}

var _ agent.Agent = (*Client)(nil)

// New returns a Claude adapter for model.
func New(apiKey, model string, opts ...option.RequestOption) *Client {
	opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	return &Client{APIKey: apiKey, Model: model, api: anthropic.NewClient(opts...)}
}

// Name identifies the backend and model.
func (c *Client) Name() string { return "anthropic:" + c.Model }

// ListModels returns the model IDs the key can use. Used by "Test connection".
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	page, err := c.api.Models.List(ctx, anthropic.ModelListParams{})
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range page.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// Step asks Claude for the next actions.
func (c *Client) Step(ctx context.Context, goal string, history []agent.Step, obs agent.Observation) ([]agent.Action, error) {
	content := []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(agent.UserText(goal, history, obs))}
	if len(obs.Screenshot) > 0 {
		content = append(content, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data:      base64.StdEncoding.EncodeToString(obs.Screenshot),
			MediaType: anthropic.BetaBase64ImageSourceMediaTypeImagePNG,
		}))
	}
	schema := agent.ActionsSchema
	tool := anthropic.BetaToolParam{
		Name:        toolName,
		Description: anthropic.String("Perform the next 1 to 3 actions toward the goal."),
		InputSchema: anthropic.BetaToolInputSchemaParam{
			Properties: schema["properties"],
			Required:   []string{"actions"},
		},
	}
	params := anthropic.BetaMessageNewParams{
		Model:     c.Model,
		MaxTokens: 16000,
		System: []anthropic.BetaTextBlockParam{{
			Text: agent.SystemPrompt + "\nAlways answer by calling the " + toolName + " tool exactly once.",
			// The system prompt and tool are the same every turn: cache them.
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Tools:    []anthropic.BetaToolUnionParam{{OfTool: &tool}},
		Messages: []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(content...)},
	}
	if fallbackModels[c.Model] {
		// If a safety classifier declines, the API retries on a fallback
		// model within the same call instead of stopping the rehearsal.
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	resp, err := c.api.Beta.Messages.New(ctx, params)
	if err != nil {
		if apiErr, ok := errors.AsType[*anthropic.Error](err); ok {
			return nil, &agent.ServiceError{Status: apiErr.StatusCode, Err: err}
		}
		return nil, err
	}
	if resp.StopReason == anthropic.BetaStopReasonRefusal {
		return nil, errors.New("Claude declined this step")
	}
	for _, block := range resp.Content {
		if tu, ok := block.AsAny().(anthropic.BetaToolUseBlock); ok && tu.Name == toolName {
			raw, _ := json.Marshal(tu.Input)
			return agent.ParseActions(string(raw))
		}
	}
	if resp.StopReason == anthropic.BetaStopReasonMaxTokens {
		return nil, errors.New("Claude's answer was cut off")
	}
	return nil, fmt.Errorf("Claude did not call %s (stop reason %s)", toolName, resp.StopReason)
}

// Ask sends one text question and returns the JSON answer, given as the
// input of a tool Claude must call.
func (c *Client) Ask(ctx context.Context, system, user string, schema map[string]any) (string, error) {
	var required []string
	if r, ok := schema["required"].([]string); ok {
		required = r
	}
	tool := anthropic.BetaToolParam{
		Name:        "answer",
		Description: anthropic.String("Give your answer."),
		InputSchema: anthropic.BetaToolInputSchemaParam{Properties: schema["properties"], Required: required},
	}
	params := anthropic.BetaMessageNewParams{
		Model:     c.Model,
		MaxTokens: 8000,
		System:    []anthropic.BetaTextBlockParam{{Text: system + "\nAlways answer by calling the answer tool exactly once."}},
		Tools:     []anthropic.BetaToolUnionParam{{OfTool: &tool}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user))},
	}
	if fallbackModels[c.Model] {
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	resp, err := c.api.Beta.Messages.New(ctx, params)
	if err != nil {
		if apiErr, ok := errors.AsType[*anthropic.Error](err); ok {
			return "", &agent.ServiceError{Status: apiErr.StatusCode, Err: err}
		}
		return "", err
	}
	if resp.StopReason == anthropic.BetaStopReasonRefusal {
		return "", errors.New("Claude declined this request")
	}
	for _, block := range resp.Content {
		if tu, ok := block.AsAny().(anthropic.BetaToolUseBlock); ok && tu.Name == "answer" {
			raw, err := json.Marshal(tu.Input)
			return string(raw), err
		}
	}
	return "", fmt.Errorf("Claude did not answer (stop reason %s)", resp.StopReason)
}
