// Package tts turns narration lines into speech, with Gemini's speech models
// or an OpenAI-compatible /audio/speech endpoint (Kokoro in the tts profile,
// or any compatible server).
package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Provider is the kind of speech service.
type Provider string

const (
	// OpenAI is any OpenAI-compatible /audio/speech server, such as Kokoro.
	OpenAI Provider = "openai"
	// Gemini is Google's Gemini speech models, with a Gemini API key.
	Gemini Provider = "gemini"
)

const (
	// DefaultVoice is the Kokoro voice used when none is set.
	DefaultVoice = "af_heart"
	// DefaultGeminiVoice is the Gemini voice used when none is set.
	DefaultGeminiVoice = "Achird"
	// DefaultGeminiModel is the Gemini speech model used when none is set.
	DefaultGeminiModel = "gemini-3.8-flash-tts"
	// GeminiBaseURL is the Gemini API.
	GeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"
)

// Voice is one choice in the voice picker.
type Voice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// geminiVoices are Gemini's prebuilt voices and their published styles.
var geminiVoices = []Voice{
	{"Achird", "Achird: friendly"}, {"Sulafat", "Sulafat: warm"}, {"Kore", "Kore: firm"},
	{"Charon", "Charon: informative"}, {"Puck", "Puck: upbeat"}, {"Zephyr", "Zephyr: bright"},
	{"Aoede", "Aoede: breezy"}, {"Leda", "Leda: youthful"}, {"Orus", "Orus: firm"},
	{"Fenrir", "Fenrir: excitable"}, {"Callirrhoe", "Callirrhoe: easy-going"}, {"Autonoe", "Autonoe: bright"},
	{"Enceladus", "Enceladus: breathy"}, {"Iapetus", "Iapetus: clear"}, {"Umbriel", "Umbriel: easy-going"},
	{"Algieba", "Algieba: smooth"}, {"Despina", "Despina: smooth"}, {"Erinome", "Erinome: clear"},
	{"Algenib", "Algenib: gravelly"}, {"Rasalgethi", "Rasalgethi: informative"}, {"Laomedeia", "Laomedeia: upbeat"},
	{"Achernar", "Achernar: soft"}, {"Alnilam", "Alnilam: firm"}, {"Schedar", "Schedar: even"},
	{"Gacrux", "Gacrux: mature"}, {"Pulcherrima", "Pulcherrima: forward"}, {"Zubenelgenubi", "Zubenelgenubi: casual"},
	{"Vindemiatrix", "Vindemiatrix: gentle"}, {"Sadachbia", "Sadachbia: lively"}, {"Sadaltager", "Sadaltager: knowledgeable"},
}

// kokoroVoices are Kokoro's English voices.
var kokoroVoices = []Voice{
	{"af_heart", "Heart: US English, female"}, {"af_bella", "Bella: US English, female"},
	{"af_nicole", "Nicole: US English, female"}, {"af_sky", "Sky: US English, female"},
	{"am_michael", "Michael: US English, male"}, {"am_adam", "Adam: US English, male"},
	{"am_fenrir", "Fenrir: US English, male"}, {"bf_emma", "Emma: British English, female"},
	{"bf_isabella", "Isabella: British English, female"}, {"bm_george", "George: British English, male"},
	{"bm_fable", "Fable: British English, male"}, {"bm_lewis", "Lewis: British English, male"},
}

// Voices lists the voices to offer for a provider.
func Voices(p Provider) []Voice {
	if p == Gemini {
		return geminiVoices
	}
	return kokoroVoices
}

func isGeminiVoice(v string) bool {
	return slices.ContainsFunc(geminiVoices, func(x Voice) bool { return strings.EqualFold(x.ID, v) })
}

// Client calls one speech service.
type Client struct {
	Provider Provider
	BaseURL  string
	APIKey   string
	Model    string
	// Voice is used when a storyboard sets none; empty means the provider's
	// default.
	Voice string
	HTTP  *http.Client
	// retryWait is the first wait after a rate limit (tests shorten it).
	retryWait time.Duration
}

// New returns a Client for an OpenAI-compatible server. model may be empty;
// Kokoro ignores it.
func New(baseURL, apiKey, model string) *Client {
	if model == "" {
		model = "kokoro"
	}
	return &Client{Provider: OpenAI, BaseURL: strings.TrimRight(baseURL, "/"), APIKey: apiKey, Model: model, HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// NewGemini returns a Client for Gemini's speech models. model may be empty.
func NewGemini(apiKey, model string) *Client {
	if model == "" || model == "kokoro" {
		model = DefaultGeminiModel
	}
	return &Client{Provider: Gemini, BaseURL: GeminiBaseURL, APIKey: apiKey, Model: model, HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// VoiceFor returns the voice Speak uses for a storyboard's voice setting.
// With Gemini, a voice Gemini doesn't have (such as a Kokoro name) is
// ignored, so switching providers doesn't break old storyboards.
func (c *Client) VoiceFor(voice string) string {
	for _, v := range []string{voice, c.Voice} {
		if v == "" || (c.Provider == Gemini && !isGeminiVoice(v)) {
			continue
		}
		return v
	}
	if c.Provider == Gemini {
		return DefaultGeminiVoice
	}
	return DefaultVoice
}

// Speak returns WAV audio for text.
func (c *Client) Speak(ctx context.Context, text, voice string) ([]byte, error) {
	voice = c.VoiceFor(voice)
	if c.Provider == Gemini {
		return c.speakGemini(ctx, text, voice)
	}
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

// speakGemini calls generateContent with audio output. Rate limits are
// common on free keys, so it waits and retries (using Google's suggested
// delay when given); a reply without audio, which these preview models
// sometimes give, is retried too.
func (c *Client) speakGemini(ctx context.Context, text, voice string) ([]byte, error) {
	body, _ := json.Marshal(map[string]any{
		"contents": []any{map[string]any{"parts": []any{map[string]any{"text": text}}}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{"voiceConfig": map[string]any{
				"prebuiltVoiceConfig": map[string]any{"voiceName": voice},
			}},
		},
	})
	tried := map[string]bool{}
	wait := c.retryWait
	if wait == 0 {
		wait = 10 * time.Second
	}
	var lastErr error
	next := wait // the wait before the next attempt
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("speech: %w (last error: %v)", ctx.Err(), lastErr)
			case <-time.After(next):
			}
			wait = min(wait*2, maxRetryWait)
			next = wait
		}
		url := strings.TrimRight(c.BaseURL, "/") + "/models/" + c.Model + ":generateContent"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", c.APIKey)
		res, err := c.HTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("speech: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		switch {
		case res.StatusCode == http.StatusTooManyRequests && dailyQuota(data):
			// Waiting won't help when the day's quota is used up, but the
			// other Gemini speech models have their own quotas and the
			// same voices: switch to the next one for the rest of this
			// client's lines.
			tried[c.Model] = true
			if m := nextGeminiModel(tried); m != "" {
				c.Model = m
				attempt-- // not a failed attempt
				next, wait = 0, c.retryWait
				if wait == 0 {
					wait = 10 * time.Second
				}
				continue
			}
			return nil, fmt.Errorf("speech: the Gemini key's daily quota for every Gemini speech model is used up (last: %s); try again tomorrow, use a paid key, or choose another voice service in Settings: %.300s", c.Model, data)
		case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
			lastErr = fmt.Errorf("speech: %s: %.300s", res.Status, data)
			// Google's suggested delay, as is (not doubled), within limits.
			if d := retryDelay(data); d > 0 {
				next = min(d, maxRetryWait)
			}
			continue
		case res.StatusCode/100 != 2:
			return nil, fmt.Errorf("speech: %s: %.300s", res.Status, data)
		}
		audio, err := geminiAudio(data)
		if err != nil {
			lastErr = err
			continue
		}
		return audio, nil
	}
	return nil, lastErr
}

// geminiSpeechModels are tried in order when one's daily quota runs out.
var geminiSpeechModels = []string{DefaultGeminiModel, "gemini-3.8-flash-lite-tts", "gemini-3.1-flash-tts-preview"}

func nextGeminiModel(tried map[string]bool) string {
	for _, m := range geminiSpeechModels {
		if !tried[m] {
			return m
		}
	}
	return ""
}

// maxRetryWait caps one wait between attempts.
const maxRetryWait = 60 * time.Second

// dailyQuota reports whether a 429 is about a per-day limit.
func dailyQuota(body []byte) bool {
	return bytes.Contains(body, []byte("PerDay")) || bytes.Contains(body, []byte("per day"))
}

var retryDelayRe = regexp.MustCompile(`"retryDelay":\s*"(\d+(?:\.\d+)?)s"`)

// retryDelay reads the wait Google suggests in a 429 response.
func retryDelay(body []byte) time.Duration {
	m := retryDelayRe.FindSubmatch(body)
	if m == nil {
		return 0
	}
	sec, _ := strconv.ParseFloat(string(m[1]), 64)
	return time.Duration(sec*float64(time.Second)) + time.Second
}

// geminiAudio pulls the audio out of a generateContent reply. Newer models
// return WAV; older ones return raw 16-bit PCM ("audio/L16;rate=24000"),
// which is wrapped in a WAV header.
func geminiAudio(data []byte) ([]byte, error) {
	var resp struct {
		Candidates []struct {
			FinishReason string `json:"finishReason"`
			Content      struct {
				Parts []struct {
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("speech: decoding Gemini reply: %w", err)
	}
	for _, cand := range resp.Candidates {
		for _, p := range cand.Content.Parts {
			if p.InlineData == nil || p.InlineData.Data == "" {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(p.InlineData.Data)
			if err != nil {
				return nil, fmt.Errorf("speech: decoding Gemini audio: %w", err)
			}
			if bytes.HasPrefix(raw, []byte("RIFF")) {
				if _, err := WAVDuration(raw); err != nil {
					return nil, fmt.Errorf("speech: Gemini returned a bad WAV file: %w", err)
				}
				return raw, nil
			}
			rate := 24000
			for _, param := range strings.Split(p.InlineData.MimeType, ";") {
				if v, ok := strings.CutPrefix(strings.TrimSpace(param), "rate="); ok {
					if n, err := strconv.Atoi(v); err == nil && n > 0 {
						rate = n
					}
				}
			}
			return PCMToWAV(raw, rate, 1), nil
		}
	}
	reason := ""
	if len(resp.Candidates) > 0 {
		reason = " (finish reason " + resp.Candidates[0].FinishReason + ")"
	}
	return nil, fmt.Errorf("speech: Gemini returned no audio%s", reason)
}

// PCMToWAV wraps 16-bit little-endian PCM samples in a WAV header.
func PCMToWAV(pcm []byte, rate, channels int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(pcm)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1)) // PCM
	binary.Write(&b, binary.LittleEndian, uint16(channels))
	binary.Write(&b, binary.LittleEndian, uint32(rate))
	binary.Write(&b, binary.LittleEndian, uint32(rate*channels*2))
	binary.Write(&b, binary.LittleEndian, uint16(channels*2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}
