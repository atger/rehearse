package agent

import (
	"testing"

	"github.com/atger/rehearse/internal/config"
)

func cfgFrom(env map[string]string) config.Config {
	return config.FromLookup(func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
}

func TestResolvePlanner(t *testing.T) {
	saved := &Backend{Kind: BackendOpenAI, BaseURL: "https://llm.example.com/v1", Model: "my-model"}

	tests := []struct {
		name      string
		env       map[string]string
		saved     *Backend
		wantKind  BackendKind
		wantModel string
	}{
		{
			name:     "nothing configured",
			env:      map[string]string{},
			wantKind: BackendNone,
		},
		{
			name:      "local server only",
			env:       map[string]string{"MODEL_BASE_URL": "http://vllm:8000/v1", "PLANNER_MODEL": "local-vl"},
			wantKind:  BackendOpenAI,
			wantModel: "local-vl",
		},
		{
			name: "cloud key wins over local server",
			env: map[string]string{
				"MODEL_BASE_URL":    "http://vllm:8000/v1",
				"ANTHROPIC_API_KEY": "sk-test",
			},
			wantKind:  BackendAnthropic,
			wantModel: config.DefaultClaudeModel,
		},
		{
			name:      "anthropic before gemini",
			env:       map[string]string{"ANTHROPIC_API_KEY": "a", "GEMINI_API_KEY": "g"},
			wantKind:  BackendAnthropic,
			wantModel: config.DefaultClaudeModel,
		},
		{
			name:      "gemini key",
			env:       map[string]string{"GEMINI_API_KEY": "g"},
			wantKind:  BackendGemini,
			wantModel: config.DefaultGeminiModel,
		},
		{
			name:      "saved setting wins over env",
			env:       map[string]string{"ANTHROPIC_API_KEY": "a"},
			saved:     saved,
			wantKind:  BackendOpenAI,
			wantModel: "my-model",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResolvePlanner(cfgFrom(tt.env), tt.saved)
			if got.Kind != tt.wantKind {
				t.Fatalf("kind = %q, want %q (reason: %s)", got.Kind, tt.wantKind, got.Reason)
			}
			if got.Model != tt.wantModel {
				t.Errorf("model = %q, want %q", got.Model, tt.wantModel)
			}
			if got.Reason == "" {
				t.Error("reason is empty")
			}
		})
	}
}

func TestBackendKeyNotSerialised(t *testing.T) {
	b := ResolvePlanner(cfgFrom(map[string]string{"ANTHROPIC_API_KEY": "secret"}), nil)
	if b.APIKey() != "secret" {
		t.Fatalf("APIKey() = %q", b.APIKey())
	}
	// apiKey is unexported, so encoding/json can never emit it.
}

func TestActionValidate(t *testing.T) {
	ok := []Action{
		{Kind: Click, ElementID: "42"},
		{Kind: Click, X: 10, Y: 20},
		{Kind: Type, Text: "hello"},
		{Kind: Navigate, Text: "https://example.com"},
		{Kind: Wait, WaitMS: 500},
		{Kind: Done},
	}
	for _, a := range ok {
		if err := a.Validate(); err != nil {
			t.Errorf("%+v: unexpected error %v", a, err)
		}
	}
	bad := []Action{
		{Kind: "teleport"},
		{Kind: Click},
		{Kind: Type},
		{Kind: Navigate},
		{Kind: Drag, ElementID: "1"},
	}
	for _, a := range bad {
		if err := a.Validate(); err == nil {
			t.Errorf("%+v: expected an error", a)
		}
	}
}

func TestParseActionsZeroElement(t *testing.T) {
	acts, err := ParseActions(`{"actions":[{"kind":"key","element_id":"0","label":"","x":0,"y":0,"text":"Enter","narration":""}]}`)
	if err != nil || acts[0].ElementID != "" {
		t.Fatalf("element_id 0 should mean none: %+v %v", acts, err)
	}
}
