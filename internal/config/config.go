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

// DefaultGeminiModel is the Gemini model used when GEMINI_API_KEY is set and
// GEMINI_MODEL is not.
const DefaultGeminiModel = "gemini-3.8-flash"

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
	ModelBaseURL string
	ModelAPIKey  string
	PlannerModel string

	// TTSBaseURL points at an OpenAI-compatible speech endpoint (Kokoro).
	TTSBaseURL string

	// SandboxURL is the sandbox agent's base URL.
	SandboxURL string
	// WindowsSandboxURL is the Windows sandbox agent's base URL, if one is
	// running (the "windows" Compose profile). Windows apps need it.
	WindowsSandboxURL string
	// LiveViewURL is the noVNC page that shows the sandbox's screen; the
	// browser opens it, so it must be reachable from the user's machine.
	LiveViewURL string
	// RecordingsDir is where the sandbox writes recordings (a volume shared
	// with the sandbox in Docker Compose).
	RecordingsDir string
	// TTSModel and TTSAPIKey are passed to the speech endpoint.
	TTSModel  string
	TTSAPIKey string
	// TTSVoice is the default narration voice; storyboards can override it.
	TTSVoice string
	// TTSProvider picks the narration service: "gemini", "openai" (the
	// server at TTSBaseURL), "off", or "" for automatic (TTSBaseURL if set,
	// else Gemini if GEMINI_API_KEY is set).
	TTSProvider string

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
	dataDir := get("REHEARSE_DATA_DIR", "./data")
	return Config{
		RecordingsDir:     get("RECORDINGS_DIR", dataDir+"/recordings"),
		Addr:              get("REHEARSE_ADDR", "127.0.0.1:8080"),
		DataDir:           dataDir,
		AppPassword:       get("APP_PASSWORD", ""),
		AnthropicAPIKey:   get("ANTHROPIC_API_KEY", ""),
		ClaudeModel:       get("CLAUDE_MODEL", DefaultClaudeModel),
		GeminiAPIKey:      get("GEMINI_API_KEY", ""),
		GeminiModel:       get("GEMINI_MODEL", DefaultGeminiModel),
		ModelBaseURL:      strings.TrimRight(get("MODEL_BASE_URL", ""), "/"),
		ModelAPIKey:       get("MODEL_API_KEY", ""),
		PlannerModel:      get("PLANNER_MODEL", ""),
		TTSBaseURL:        strings.TrimRight(get("TTS_BASE_URL", ""), "/"),
		SandboxURL:        strings.TrimRight(get("SANDBOX_URL", "http://localhost:7070"), "/"),
		WindowsSandboxURL: strings.TrimRight(get("WINDOWS_SANDBOX_URL", ""), "/"),
		TTSModel:          get("TTS_MODEL", ""),
		LiveViewURL:       get("LIVE_VIEW_URL", "http://localhost:6080/vnc.html"),
		TTSAPIKey:         get("TTS_API_KEY", ""),
		TTSVoice:          get("TTS_VOICE", ""),
		TTSProvider:       strings.ToLower(get("TTS_PROVIDER", "")),
		InContainer:       get("REHEARSE_IN_CONTAINER", "") == "1",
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
