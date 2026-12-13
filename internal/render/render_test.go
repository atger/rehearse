package render

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestKeyframesIncreaseAndReturnHome(t *testing.T) {
	s := Spec{ScreenW: 1920, ScreenH: 1080, Zoom: 1.6, Events: []Event{
		{AtMS: 1000, EndMS: 1300, X: 400, Y: 300, Point: true},
		{AtMS: 2000, EndMS: 2500, X: 800, Y: 600, Point: true}, // close: pans, no zoom-out between
		{AtMS: 9000, EndMS: 9100},                              // key press: zoom out
	}}
	keys := keyframes(s, 1920, 1080)
	for i := 1; i < len(keys); i++ {
		if keys[i].t <= keys[i-1].t {
			t.Fatalf("keyframe %d time %v not after %v", i, keys[i].t, keys[i-1].t)
		}
	}
	last := keys[len(keys)-1]
	if last.z != 1 || last.cx != 960 || last.cy != 540 {
		t.Fatalf("camera does not return home: %+v", last)
	}
	// Between the two close clicks the camera must stay zoomed.
	for _, k := range keys {
		if k.t > 1.3 && k.t < 2.2 && k.z == 1 {
			t.Fatalf("zoomed out between close actions: %+v", keys)
		}
	}
}

func TestNoZoom(t *testing.T) {
	s := Spec{ScreenW: 1920, ScreenH: 1080, Zoom: 1, Events: []Event{{AtMS: 1000, X: 10, Y: 10, Point: true}}}
	for _, k := range keyframes(s, 1920, 1080) {
		if k.z != 1 {
			t.Fatalf("zoom disabled but got %+v", k)
		}
	}
}

func TestSRT(t *testing.T) {
	got := SRT([]Clip{
		{AtMS: 1000, DurMS: 2500, Text: "First"},
		{AtMS: 2000, DurMS: 1000, Text: "Second, cut the first short"},
		{AtMS: 5000, Text: "  "},
	})
	want := "1\n00:00:01,000 --> 00:00:02,000\nFirst\n\n2\n00:00:02,000 --> 00:00:03,500\nSecond, cut the first short\n\n"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

// TestRenderWithFFmpeg renders a short synthetic recording end to end.
func TestRenderWithFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if testing.Short() {
		t.Skip("short mode")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "rec.mp4")
	voice := filepath.Join(dir, "voice.wav")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30:duration=4", "-c:v", "libx264", "-preset", "ultrafast", in)
	run("-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ar", "24000", voice)

	hasLibass := strings.Contains(func() string { o, _ := exec.Command("ffmpeg", "-hide_banner", "-filters").Output(); return string(o) }(), " subtitles ")
	for _, aspect := range []string{"16:9", "9:16"} {
		out := filepath.Join(dir, "out-"+strings.ReplaceAll(aspect, ":", "x")+".mp4")
		err := Run(context.Background(), Spec{
			Input: in, Output: out, ScreenW: 1920, ScreenH: 1080, Aspect: aspect, Zoom: 1.6,
			Events: []Event{
				{AtMS: 800, EndMS: 1000, ClickMS: 950, X: 1500, Y: 200, Point: true},
				{AtMS: 2000, EndMS: 2300, ClickMS: 2200, X: 20, Y: 1070, Point: true}, // a ring at the edge
			},
			Clips:    []Clip{{Path: voice, AtMS: 800, DurMS: 1000, Text: "Click here, it's easy: really."}},
			Captions: hasLibass, DurationMS: 4000, WorkDir: filepath.Join(dir, "work-"+aspect[:1]),
		})
		if err != nil {
			t.Fatalf("%s: %v", aspect, err)
		}
		probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,width,height:format=duration", "-of", "json", out).Output()
		if err != nil {
			t.Fatal(err)
		}
		var info struct {
			Streams []struct {
				CodecType     string `json:"codec_type"`
				Width, Height int
			}
			Format struct{ Duration string }
		}
		json.Unmarshal(probe, &info)
		wantW, wantH := 1920, 1080
		if aspect == "9:16" {
			wantW, wantH = 1080, 1920
		}
		if len(info.Streams) != 2 || info.Streams[0].Width != wantW || info.Streams[0].Height != wantH {
			t.Fatalf("%s: unexpected streams %+v", aspect, info.Streams)
		}
		if d, _ := strconv.ParseFloat(info.Format.Duration, 64); d < 3.8 || d > 4.3 {
			t.Fatalf("%s: duration %v, want about 4s", aspect, d)
		}
		os.Remove(out)
	}
}
