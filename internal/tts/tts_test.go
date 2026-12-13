package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// wav builds a mono 16-bit WAV of the given length.
func wav(rate int, d time.Duration) []byte {
	n := int(float64(rate)*d.Seconds()) * 2
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + n))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(1))
	w(uint32(rate))
	w(uint32(rate * 2))
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(n))
	b.Write(make([]byte, n))
	return b.Bytes()
}

func TestWAVDuration(t *testing.T) {
	got, err := WAVDuration(wav(24000, 1500*time.Millisecond))
	if err != nil || got != 1500*time.Millisecond {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := WAVDuration([]byte("ID3 not a wav")); err == nil {
		t.Fatal("want error for non-WAV data")
	}
}

func TestSpeak(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		if r.URL.Path != "/v1/audio/speech" || in["voice"] != DefaultVoice || in["response_format"] != "wav" {
			http.Error(w, "bad request", 400)
			return
		}
		w.Write(wav(24000, time.Second))
	}))
	defer srv.Close()
	audio, err := New(srv.URL+"/v1/", "", "").Speak(context.Background(), "Hello", "")
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := WAVDuration(audio); d != time.Second {
		t.Fatalf("duration %v", d)
	}
}

func TestVoiceFor(t *testing.T) {
	c := New("http://x", "", "")
	if got := c.VoiceFor(""); got != DefaultVoice {
		t.Errorf("no voices set: got %q, want %q", got, DefaultVoice)
	}
	c.Voice = "bf_emma"
	if got := c.VoiceFor(""); got != "bf_emma" {
		t.Errorf("settings voice: got %q", got)
	}
	if got := c.VoiceFor("am_adam"); got != "am_adam" {
		t.Errorf("storyboard voice should win: got %q", got)
	}
}

func TestGeminiVoiceFor(t *testing.T) {
	c := NewGemini("k", "")
	if got := c.VoiceFor(""); got != DefaultGeminiVoice {
		t.Errorf("no voices set: got %q", got)
	}
	c.Voice = "af_heart" // a Kokoro voice left over in settings
	if got := c.VoiceFor(""); got != DefaultGeminiVoice {
		t.Errorf("Kokoro voice should be ignored: got %q", got)
	}
	if got := c.VoiceFor("Puck"); got != "Puck" {
		t.Errorf("storyboard voice should win: got %q", got)
	}
	if c.Model != DefaultGeminiModel {
		t.Errorf("model = %q", c.Model)
	}
}

func TestSpeakGemini(t *testing.T) {
	pcm := make([]byte, 48000) // 1 s of 24 kHz 16-bit mono
	wav := PCMToWAV(pcm, 24000, 1)
	calls := 0
	var gotVoice, gotKey, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotKey, gotPath = r.Header.Get("x-goog-api-key"), r.URL.Path
		var body struct {
			GenerationConfig struct {
				SpeechConfig struct {
					VoiceConfig struct {
						PrebuiltVoiceConfig struct{ VoiceName string } `json:"prebuiltVoiceConfig"`
					} `json:"voiceConfig"`
				} `json:"speechConfig"`
			} `json:"generationConfig"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		gotVoice = body.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName
		switch calls {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"code":429}}`))
		case 2:
			w.Write([]byte(`{"candidates":[{"finishReason":"OTHER","content":{"parts":[{"text":"hi"}]}}]}`))
		case 3:
			fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/L16;codec=pcm;rate=24000","data":%q}}]}}]}`, base64.StdEncoding.EncodeToString(pcm))
		default:
			fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/wav","data":%q}}]}}]}`, base64.StdEncoding.EncodeToString(wav))
		}
	}))
	defer srv.Close()
	c := NewGemini("secret", "")
	c.BaseURL, c.retryWait = srv.URL, time.Millisecond

	audio, err := c.Speak(context.Background(), "Hello", "Puck")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3 (rate limit, no audio, then PCM)", calls)
	}
	if d, err := WAVDuration(audio); err != nil || d != time.Second {
		t.Errorf("PCM reply: duration %v, %v", d, err)
	}
	if gotVoice != "Puck" || gotKey != "secret" || gotPath != "/models/"+DefaultGeminiModel+":generateContent" {
		t.Errorf("request: voice %q key %q path %q", gotVoice, gotKey, gotPath)
	}
	audio, err = c.Speak(context.Background(), "Hello", "")
	if err != nil || !bytes.Equal(audio, wav) {
		t.Errorf("WAV reply should pass through: %v", err)
	}
}

func TestSpeakGeminiRefused(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":{"message":"API key not valid"}}`))
	}))
	defer srv.Close()
	c := NewGemini("bad", "")
	c.BaseURL, c.retryWait = srv.URL, time.Millisecond
	if _, err := c.Speak(context.Background(), "Hello", ""); err == nil || !strings.Contains(err.Error(), "API key not valid") || calls != 1 {
		t.Fatalf("want one call and the server's message, got %d calls, %v", calls, err)
	}
}

func TestRetryDelay(t *testing.T) {
	body := []byte(`{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay": "23s"}]}}`)
	if got := retryDelay(body); got != 24*time.Second {
		t.Errorf("got %v", got)
	}
}

func TestSpeakGeminiDailyQuota(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"details":[{"violations":[{"quotaId":"GenerateRequestsPerDayPerProjectPerModel-FreeTier"}]},{"retryDelay":"50s"}]}}`))
	}))
	defer srv.Close()
	c := NewGemini("k", "")
	c.BaseURL, c.retryWait = srv.URL, time.Millisecond
	_, err := c.Speak(context.Background(), "Hello", "")
	if err == nil || !strings.Contains(err.Error(), "daily quota") || calls != len(geminiSpeechModels) {
		t.Fatalf("want one call per speech model and a daily-quota error, got %d calls, %v", calls, err)
	}
}

func TestSpeakGeminiSwitchesModelOnDailyQuota(t *testing.T) {
	var paths []string
	pcm := make([]byte, 4800)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.Contains(r.URL.Path, DefaultGeminiModel+":") {
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"details":[{"violations":[{"quotaId":"GenerateRequestsPerDayPerProjectPerModel-FreeTier"}]}]}}`))
			return
		}
		fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/L16;rate=24000","data":%q}}]}}]}`, base64.StdEncoding.EncodeToString(pcm))
	}))
	defer srv.Close()
	c := NewGemini("k", "")
	c.BaseURL, c.retryWait = srv.URL, time.Millisecond
	if _, err := c.Speak(context.Background(), "Hello", ""); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || c.Model != geminiSpeechModels[1] {
		t.Fatalf("want a switch to %s, got model %s after %v", geminiSpeechModels[1], c.Model, paths)
	}
}
