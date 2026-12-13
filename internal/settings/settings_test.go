package settings

import (
	"context"
	"testing"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/tts"
)

func open(t *testing.T, cfg config.Config) *Manager {
	t.Helper()
	cfg.DataDir = t.TempDir()
	st, err := store.Open(context.Background(), cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m, err := Open(st, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func ptr(s string) *string { return &s }

func TestSpeechChoice(t *testing.T) {
	ctx := context.Background()

	if c := open(t, config.Config{}).Speech(ctx); c != nil {
		t.Fatalf("no key and no server: want narration off, got %+v", c)
	}

	// A Gemini key turns on Gemini narration by itself.
	m := open(t, config.Config{GeminiAPIKey: "g", TTSVoice: "Puck"})
	c := m.Speech(ctx)
	if c == nil || c.Provider != tts.Gemini || c.APIKey != "g" || c.VoiceFor("") != "Puck" {
		t.Fatalf("Gemini key: got %+v", c)
	}

	// TTS_BASE_URL wins over the Gemini key, unless TTS_PROVIDER says gemini.
	if c := open(t, config.Config{GeminiAPIKey: "g", TTSBaseURL: "http://tts:8880/v1"}).Speech(ctx); c == nil || c.Provider != tts.OpenAI {
		t.Fatalf("TTS_BASE_URL: got %+v", c)
	}
	if c := open(t, config.Config{GeminiAPIKey: "g", TTSBaseURL: "http://tts", TTSProvider: "gemini"}).Speech(ctx); c == nil || c.Provider != tts.Gemini {
		t.Fatalf("TTS_PROVIDER=gemini: got %+v", c)
	}
	if c := open(t, config.Config{GeminiAPIKey: "g", TTSProvider: "off"}).Speech(ctx); c != nil {
		t.Fatalf("TTS_PROVIDER=off: got %+v", c)
	}

	// Saved settings win, and can turn narration off.
	if err := m.SetSpeech(ctx, &Update{Kind: agent.BackendGemini, Voice: "Kore"}); err != nil {
		t.Fatal(err)
	}
	if c := m.Speech(ctx); c == nil || c.APIKey != "g" || c.VoiceFor("") != "Kore" {
		t.Fatalf("saved Gemini without a key should reuse GEMINI_API_KEY: got %+v", c)
	}
	if err := m.SetSpeech(ctx, &Update{Kind: SpeechOff}); err != nil {
		t.Fatal(err)
	}
	if c := m.Speech(ctx); c != nil {
		t.Fatalf("saved off: got %+v", c)
	}
	v, _ := m.View(ctx)
	if v.SpeechProvider != "" || !v.GeminiKeyAvailable {
		t.Fatalf("view: %+v", v)
	}
}

func TestSpeechNeedsGeminiKey(t *testing.T) {
	ctx := context.Background()
	m := open(t, config.Config{})
	if err := m.SetSpeech(ctx, &Update{Kind: agent.BackendGemini}); err == nil {
		t.Fatal("want an error without any Gemini key")
	}
	// A key saved for a Gemini planner is reused.
	if err := m.SetPlanner(ctx, &Update{Kind: agent.BackendGemini, APIKey: ptr("p")}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSpeech(ctx, &Update{Kind: agent.BackendGemini}); err != nil {
		t.Fatal(err)
	}
	if c := m.Speech(ctx); c == nil || c.APIKey != "p" {
		t.Fatalf("got %+v", c)
	}
	if _, err := m.SpeechFor(ctx, Update{Kind: agent.BackendGemini, Voice: "Puck"}); err != nil {
		t.Fatalf("preview: %v", err)
	}
}
