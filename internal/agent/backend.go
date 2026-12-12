package agent

import "github.com/atger/rehearse/internal/config"

// BackendKind names a model provider type.
type BackendKind string

const (
	BackendNone      BackendKind = "none"
	BackendOpenAI    BackendKind = "openai_compatible"
	BackendAnthropic BackendKind = "anthropic"
	BackendGemini    BackendKind = "gemini"
)

// Backend is the model connection chosen for a role.
type Backend struct {
	Kind    BackendKind `json:"kind"`
	BaseURL string      `json:"base_url,omitempty"`
	Model   string      `json:"model,omitempty"`
	// Source says where the choice came from: "settings", "env" or "".
	Source string `json:"source"`
	// Reason explains the choice in plain words, for the setup page.
	Reason string `json:"reason"`

	apiKey string
}

// APIKey returns the key for this backend. It is not serialised.
func (b Backend) APIKey() string { return b.apiKey }

// WithAPIKey returns a copy of b that carries key.
func (b Backend) WithAPIKey(key string) Backend { b.apiKey = key; return b }

// Configured reports whether a usable backend was found.
func (b Backend) Configured() bool { return b.Kind != BackendNone }

// ResolvePlanner picks the planner backend. Order:
//
//  1. saved, a connection saved in the Settings page (nil if none)
//  2. ANTHROPIC_API_KEY, then GEMINI_API_KEY
//  3. MODEL_BASE_URL (bundled vLLM or Ollama, or any OpenAI-compatible server)
//  4. none: the setup page explains the options
//
// Self-hosted models are the default; cloud models are used only when their
// key is set.
func ResolvePlanner(cfg config.Config, saved *Backend) Backend {
	if saved != nil && saved.Configured() {
		b := *saved
		b.Source = "settings"
		if b.Reason == "" {
			b.Reason = "saved in Settings"
		}
		return b
	}
	switch {
	case cfg.AnthropicAPIKey != "":
		return Backend{
			Kind: BackendAnthropic, Model: cfg.ClaudeModel, Source: "env",
			Reason: "ANTHROPIC_API_KEY is set", apiKey: cfg.AnthropicAPIKey,
		}
	case cfg.GeminiAPIKey != "":
		return Backend{
			Kind: BackendGemini, Model: cfg.GeminiModel, Source: "env",
			Reason: "GEMINI_API_KEY is set", apiKey: cfg.GeminiAPIKey,
		}
	case cfg.ModelBaseURL != "":
		return Backend{
			Kind: BackendOpenAI, BaseURL: cfg.ModelBaseURL, Model: cfg.PlannerModel,
			Source: "env", Reason: "MODEL_BASE_URL is set", apiKey: cfg.ModelAPIKey,
		}
	}
	return Backend{
		Kind:   BackendNone,
		Reason: "no API key and no MODEL_BASE_URL: start the vllm or ollama profile, or add a key to .env",
	}
}
