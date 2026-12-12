// Package config loads rehearse's settings from environment variables.
//
// Docker Compose passes the values from .env to the app container. Settings
// saved in the web UI are stored in SQLite and take precedence over these.
package config

import (
	"fmt"
	"os"
	"strings"
)

// DefaultClaudeModel is the Claude model used when ANTHROPIC_API_KEY is set
// and CLAUDE_MODEL is not.
const DefaultClaudeModel = "claude-opus-5-5"

// Config is the process-wide configuration read at startup.
type Config struct {
	// Addr is the address the HTTP server listens on.
	Addr string
	// DataDir holds the SQLite database, recordings and exports.
	DataDir string
	// AppPassword, when set, protects the UI and API with HTTP basic auth.
	AppPassword string

	// Cloud models: used when a key is set.
	AnthropicAPIKey string
	ClaudeModel     string
	GeminiAPIKey    string
	GeminiModel     string

	// Self-hosted OpenAI-compatible server (vLLM, Ollama, ...): used when no
	// cloud key is set.
	ModelBaseURL  string
	ModelAPIKey   string
	PlannerModel  string
	GrounderModel string

	// TTSBaseURL points at an OpenAI-compatible speech endpoint (Kokoro).
	TTSBaseURL string

	// SandboxURL is the sandbox agent's base URL.
	SandboxURL string
	// PlaywrightURL is the Playwright server's WebSocket endpoint in the sandbox.
	PlaywrightURL string

	// InContainer is true inside the Docker image, where the app listens on
	// 0.0.0.0 and Compose publishes the port on 127.0.0.1 only.
	InContainer bool
}

// Load reads the configuration from the environment.
func Load() Config {
	return FromLookup(os.LookupEnv)
}

// FromLookup builds a Config from any lookup function, which makes it easy to
// test without touching the process environment.
func FromLookup(lookup func(string) (string, bool)) Config {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	return Config{
		Addr:            get("REHEARSE_ADDR", "127.0.0.1:8080"),
		DataDir:         get("REHEARSE_DATA_DIR", "./data"),
		AppPassword:     get("APP_PASSWORD", ""),
		AnthropicAPIKey: get("ANTHROPIC_API_KEY", ""),
		ClaudeModel:     get("CLAUDE_MODEL", DefaultClaudeModel),
		GeminiAPIKey:    get("GEMINI_API_KEY", ""),
		GeminiModel:     get("GEMINI_MODEL", ""),
		ModelBaseURL:    strings.TrimRight(get("MODEL_BASE_URL", ""), "/"),
		ModelAPIKey:     get("MODEL_API_KEY", ""),
		PlannerModel:    get("PLANNER_MODEL", ""),
		GrounderModel:   get("GROUNDER_MODEL", ""),
		TTSBaseURL:      strings.TrimRight(get("TTS_BASE_URL", ""), "/"),
		SandboxURL:      strings.TrimRight(get("SANDBOX_URL", "http://localhost:7070"), "/"),
		PlaywrightURL:   get("PLAYWRIGHT_URL", "ws://localhost:3000/"),
		InContainer:     get("REHEARSE_IN_CONTAINER", "") == "1",
	}
}

// Validate reports settings that make the server unsafe or unusable.
func (c Config) Validate() error {
	if c.AppPassword == "" && !c.InContainer && !isLoopback(c.Addr) {
		return fmt.Errorf("REHEARSE_ADDR %q is not a loopback address: set APP_PASSWORD before exposing rehearse to other machines", c.Addr)
	}
	return nil
}

// isLoopback reports whether addr only accepts local connections.
func isLoopback(addr string) bool {
	host := addr
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		host = addr[:i]
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}
