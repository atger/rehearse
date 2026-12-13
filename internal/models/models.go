// Package models builds the Agent for a resolved model backend.
package models

import (
	"errors"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/agent/claude"
	"github.com/atger/rehearse/internal/agent/gemini"
	"github.com/atger/rehearse/internal/agent/openai"
)

// New returns the Agent for b, or an error explaining why none is configured.
func New(b agent.Backend) (agent.Agent, error) {
	switch b.Kind {
	case agent.BackendOpenAI:
		return openai.New(b.BaseURL, b.APIKey(), b.Model), nil
	case agent.BackendAnthropic:
		return claude.New(b.APIKey(), b.Model), nil
	case agent.BackendGemini:
		return gemini.New(b.APIKey(), b.Model), nil
	}
	return nil, errors.New(b.Reason)
}

// NewAsker returns the chat model for b: the same model as the planner.
func NewAsker(b agent.Backend) (agent.Asker, error) {
	a, err := New(b)
	if err != nil {
		return nil, err
	}
	if asker, ok := a.(agent.Asker); ok {
		return asker, nil
	}
	return nil, errors.New("this model can't answer chat messages")
}
