// Package tts turns narration lines into speech with an OpenAI-compatible
// /audio/speech endpoint (Kokoro in the tts profile, or any compatible
// server).
package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultVoice is used when a storyboard sets none (a Kokoro voice).
const DefaultVoice = "af_heart"

// Client calls one speech server.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	// Voice is used when a storyboard sets none; empty means DefaultVoice.
	Voice string
	HTTP  *http.Client
}

// New returns a Client. model may be empty; Kokoro ignores it.
func New(baseURL, apiKey, model string) *Client {
	if model == "" {
		model = "kokoro"
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), APIKey: apiKey, Model: model, HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// VoiceFor returns the voice Speak uses for a storyboard's voice setting.
func (c *Client) VoiceFor(voice string) string {
	if voice != "" {
		return voice
	}
	if c.Voice != "" {
		return c.Voice
	}
	return DefaultVoice
}

// Speak returns WAV audio for text.
func (c *Client) Speak(ctx context.Context, text, voice string) ([]byte, error) {
	voice = c.VoiceFor(voice)
	body, _ := json.Marshal(map[string]any{
		"model": c.Model, "input": text, "voice": voice, "response_format": "wav",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audio/speech", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("speech: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("speech: %s: %.200s", res.Status, data)
	}
	if _, err := WAVDuration(data); err != nil {
		return nil, fmt.Errorf("speech server did not return WAV audio: %w", err)
	}
	return data, nil
}

// WAVDuration reads the length of a PCM WAV file from its header.
func WAVDuration(data []byte) (time.Duration, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, errors.New("not a WAV file")
	}
	var byteRate uint32
	for pos := 12; pos+8 <= len(data); {
		id := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		body := pos + 8
		switch id {
		case "fmt ":
			if body+12 > len(data) {
				return 0, errors.New("short fmt chunk")
			}
			byteRate = binary.LittleEndian.Uint32(data[body+8 : body+12])
		case "data":
			if byteRate == 0 {
				return 0, errors.New("data before fmt chunk")
			}
			// Streaming servers may write a placeholder size; trust the bytes we have.
			if size == 0 || size == 0xFFFFFFFF || body+size > len(data) {
				size = len(data) - body
			}
			return time.Duration(float64(size) / float64(byteRate) * float64(time.Second)), nil
		}
		pos = body + size + size%2
	}
	return 0, errors.New("no data chunk")
}
