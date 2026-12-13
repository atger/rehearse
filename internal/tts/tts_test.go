package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
