// Package settings stores the model and narration connections chosen in the
// Settings page. They override .env. API keys are encrypted at rest with a
// key generated on first run (data/secret.key), and never returned by the API.
package settings

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/tts"
)

// Connection is one saved model or speech endpoint.
type Connection struct {
	Kind    agent.BackendKind `json:"kind,omitempty"`
	BaseURL string            `json:"base_url,omitempty"`
	Model   string            `json:"model,omitempty"`
	// Voice is the default narration voice (speech only).
	Voice string `json:"voice,omitempty"`
	// APIKeyEnc is the encrypted API key; never sent to the browser.
	APIKeyEnc string `json:"api_key_enc,omitempty"`
}

// Saved is everything stored under the "connections" setting.
type Saved struct {
	Planner *Connection `json:"planner,omitempty"`
	Speech  *Connection `json:"speech,omitempty"`
}

// Manager reads and writes settings.
type Manager struct {
	store *store.Store
	cfg   config.Config
	key   []byte
}

const settingKey = "connections"

// Open loads (or creates) the secret key in the data directory.
func Open(st *store.Store, cfg config.Config) (*Manager, error) {
	path := filepath.Join(cfg.DataDir, "secret.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, key, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s is not a 32-byte key", path)
	}
	return &Manager{store: st, cfg: cfg, key: key}, nil
}

// Load returns the saved settings.
func (m *Manager) Load(ctx context.Context) (Saved, error) {
	var s Saved
	raw, err := m.store.GetSetting(ctx, settingKey)
	if err != nil || raw == "" {
		return s, err
	}
	return s, json.Unmarshal([]byte(raw), &s)
}

func (m *Manager) save(ctx context.Context, s Saved) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return m.store.SetSetting(ctx, settingKey, string(raw))
}

// Update describes a change from the Settings page. APIKey nil keeps the
// saved key; an empty string clears it.
type Update struct {
	Kind    agent.BackendKind `json:"kind"`
	BaseURL string            `json:"base_url"`
	Model   string            `json:"model"`
	Voice   string            `json:"voice"`
	APIKey  *string           `json:"api_key"`
}

// apply turns an update into a connection, keeping the old key if asked.
func (m *Manager) apply(old *Connection, u Update) (*Connection, error) {
	c := &Connection{Kind: u.Kind, BaseURL: u.BaseURL, Model: u.Model, Voice: u.Voice}
	switch {
	case u.APIKey == nil && old != nil:
		c.APIKeyEnc = old.APIKeyEnc
	case u.APIKey != nil && *u.APIKey != "":
		enc, err := m.encrypt(*u.APIKey)
		if err != nil {
			return nil, err
		}
		c.APIKeyEnc = enc
	}
	return c, nil
}

// SetPlanner saves the planner connection; a nil update removes it (back to .env).
func (m *Manager) SetPlanner(ctx context.Context, u *Update) error {
	s, err := m.Load(ctx)
	if err != nil {
		return err
	}
	if u == nil {
		s.Planner = nil
		return m.save(ctx, s)
	}
	switch u.Kind {
	case agent.BackendOpenAI:
		if u.BaseURL == "" {
			return errors.New("base_url is required for an OpenAI-compatible server")
		}
	case agent.BackendAnthropic, agent.BackendGemini:
	default:
		return fmt.Errorf("unknown kind %q", u.Kind)
	}
	if s.Planner, err = m.apply(s.Planner, *u); err != nil {
		return err
	}
	return m.save(ctx, s)
}

// SetSpeech saves the narration connection; nil removes it.
func (m *Manager) SetSpeech(ctx context.Context, u *Update) error {
	s, err := m.Load(ctx)
	if err != nil {
		return err
	}
	if u == nil {
		s.Speech = nil
		return m.save(ctx, s)
	}
	if u.BaseURL == "" {
		return errors.New("base_url is required")
	}
	if s.Speech, err = m.apply(s.Speech, *u); err != nil {
		return err
	}
	return m.save(ctx, s)
}

// Planner resolves the planner backend: saved settings first, then .env.
func (m *Manager) Planner(ctx context.Context) agent.Backend {
	s, err := m.Load(ctx)
	if err != nil || s.Planner == nil {
		return agent.ResolvePlanner(m.cfg, nil)
	}
	b := agent.Backend{Kind: s.Planner.Kind, BaseURL: s.Planner.BaseURL, Model: s.Planner.Model}
	if b.Model == "" {
		switch b.Kind {
		case agent.BackendAnthropic:
			b.Model = config.DefaultClaudeModel
		case agent.BackendGemini:
			b.Model = config.DefaultGeminiModel
		}
	}
	key, err := m.decrypt(s.Planner.APIKeyEnc)
	if err != nil {
		return agent.Backend{Kind: agent.BackendNone, Reason: "the saved API key can't be decrypted (was data/secret.key replaced?): save it again in Settings"}
	}
	b = b.WithAPIKey(key)
	return agent.ResolvePlanner(m.cfg, &b)
}

// Speech returns the narration client, or nil when narration is off.
func (m *Manager) Speech(ctx context.Context) *tts.Client {
	s, _ := m.Load(ctx)
	if s.Speech != nil {
		key, _ := m.decrypt(s.Speech.APIKeyEnc)
		c := tts.New(s.Speech.BaseURL, key, s.Speech.Model)
		c.Voice = s.Speech.Voice
		return c
	}
	if m.cfg.TTSBaseURL != "" {
		c := tts.New(m.cfg.TTSBaseURL, m.cfg.TTSAPIKey, m.cfg.TTSModel)
		c.Voice = m.cfg.TTSVoice
		return c
	}
	return nil
}

// Public is what the Settings page sees: no keys, only whether one is saved.
type Public struct {
	Kind      agent.BackendKind `json:"kind,omitempty"`
	BaseURL   string            `json:"base_url,omitempty"`
	Model     string            `json:"model,omitempty"`
	Voice     string            `json:"voice,omitempty"`
	HasAPIKey bool              `json:"has_api_key"`
}

func public(c *Connection) *Public {
	if c == nil {
		return nil
	}
	return &Public{Kind: c.Kind, BaseURL: c.BaseURL, Model: c.Model, Voice: c.Voice, HasAPIKey: c.APIKeyEnc != ""}
}

// View is the Settings page's data.
type View struct {
	Planner *Public `json:"planner"`
	Speech  *Public `json:"speech"`
	// Effective is the planner rehearse will use right now, and why.
	Effective agent.Backend `json:"effective"`
	// SpeechSource is "settings", "env" or "" (narration off).
	SpeechSource string `json:"speech_source"`
	SpeechURL    string `json:"speech_url,omitempty"`
}

// View returns the Settings page's data.
func (m *Manager) View(ctx context.Context) (View, error) {
	s, err := m.Load(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Planner: public(s.Planner), Speech: public(s.Speech), Effective: m.Planner(ctx)}
	switch {
	case s.Speech != nil:
		v.SpeechSource, v.SpeechURL = "settings", s.Speech.BaseURL
	case m.cfg.TTSBaseURL != "":
		v.SpeechSource, v.SpeechURL = "env", m.cfg.TTSBaseURL
	}
	return v, nil
}

func (m *Manager) encrypt(plain string) (string, error) {
	block, err := aes.NewCipher(m.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), nil)), nil
}

func (m *Manager) decrypt(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	data, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(m.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	return string(plain), err
}
