// Package render turns a raw screen recording into the finished video:
// automatic zoom toward each action, the chosen aspect ratio, narration
// placed at each step, and captions. It drives FFmpeg.
package render

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Event is one replayed action, timed against the recording.
type Event struct {
	// AtMS and EndMS are when the action started and finished.
	AtMS, EndMS int
	// X, Y is the action's screen point; Point is false for actions without
	// one (key presses, navigation), which zoom back out.
	X, Y  int
	Point bool
	// ClickMS is when the mouse button went down at X, Y; 0 for none. A
	// ring is drawn there so viewers see what was clicked.
	ClickMS int
}

// Clip is a narration line that starts at AtMS. Path is its audio file;
// without one (no speech server) the line is only used for captions.
type Clip struct {
	Path string
	AtMS int
	Text string
	// DurMS is the clip length, used for captions.
	DurMS int
}

// Spec describes one render.
type Spec struct {
	Input, Output string
	// ScreenW, ScreenH is the recording's size.
	ScreenW, ScreenH int
	// Aspect is "16:9" (default), "9:16" or "1:1".
	Aspect string
	// Zoom is the zoom level on actions; 1 or less disables zoom.
	Zoom   float64
	Events []Event
	Clips  []Clip
	// Captions burns the narration text into the video.
	Captions bool
	// DurationMS is the recording length.
	DurationMS int
	// WorkDir holds intermediate files (filter script, captions).
	WorkDir string
}

// outputSize returns the video size for an aspect ratio, and the source
// window (w0 x h0) of that aspect that fits the screen at zoom 1.
func outputSize(aspect string, sw, sh int) (ow, oh int, w0, h0 float64) {
	switch aspect {
	case "9:16":
		return 1080, 1920, float64(sh) * 9 / 16, float64(sh)
	case "1:1":
		return 1080, 1080, float64(sh), float64(sh)
	}
	return 1920, 1080, float64(sw), float64(sh)
}

// key is a camera keyframe: zoom z centred on (cx, cy) at time t (seconds).
type key struct{ t, z, cx, cy float64 }

// Camera timings, in seconds.
const (
	easeIn   = 0.6 // zoom-in duration, ending just after the action starts
	lead     = 0.2 // how far into the action the zoom-in completes
	hold     = 1.2 // stay zoomed this long after the action ends
	easeOut  = 0.7 // zoom-out duration
	mergeGap = 1.5 // pan directly when the next action is this close
)

// keyframes plans the camera from the events.
func keyframes(s Spec, w0, h0 float64) []key {
	sw, sh := float64(s.ScreenW), float64(s.ScreenH)
	home := key{0, 1, sw / 2, sh / 2}
	keys := []key{home}
	add := func(k key) {
		last := keys[len(keys)-1]
		if k.t <= last.t {
			k.t = last.t + 0.05
		}
		keys = append(keys, k)
	}
	zoomed := false
	var holdUntil float64
	for i, e := range s.Events {
		at, end := float64(e.AtMS)/1000, float64(max(e.EndMS, e.AtMS))/1000
		if !e.Point {
			if zoomed {
				start := max(holdUntil, keys[len(keys)-1].t)
				add(key{start, keys[len(keys)-1].z, keys[len(keys)-1].cx, keys[len(keys)-1].cy})
				add(key{start + easeOut, 1, home.cx, home.cy})
				zoomed = false
			}
			continue
		}
		target := key{at + lead, s.Zoom, float64(e.X), float64(e.Y)}
		if s.Zoom <= 1 {
			target.z = 1
		}
		if zoomed {
			// Pan from the previous target.
			add(key{max(at-easeIn+lead, keys[len(keys)-1].t), keys[len(keys)-1].z, keys[len(keys)-1].cx, keys[len(keys)-1].cy})
		} else {
			add(key{max(at-easeIn+lead, 0), 1, home.cx, home.cy})
		}
		add(target)
		zoomed = true
		holdUntil = end + hold
		next := i + 1
		if next < len(s.Events) && s.Events[next].Point && float64(s.Events[next].AtMS)/1000-holdUntil < mergeGap {
			continue
		}
		add(key{holdUntil, target.z, target.cx, target.cy})
		add(key{holdUntil + easeOut, 1, home.cx, home.cy})
		zoomed = false
	}
	// In portrait or square video the window can't show the whole screen,
	// so at zoom 1 it follows the last action horizontally instead of
	// sitting in the middle.
	if w0 < sw-1 {
		lastX := home.cx
		for i := range keys {
			if keys[i].z > 1.001 || (i > 0 && keys[i].cx != home.cx) {
				lastX = keys[i].cx
			}
			if keys[i].cx == home.cx && keys[i].z <= 1.001 {
				keys[i].cx = lastX
			}
		}
	}
	return keys
}

// expr builds a piecewise FFmpeg expression of t that eases between
// keyframe values with smoothstep.
func expr(keys []key, val func(key) float64) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }
	out := f(val(keys[len(keys)-1]))
	for i := len(keys) - 2; i >= 0; i-- {
		a, b := keys[i], keys[i+1]
		va, vb := val(a), val(b)
		var seg string
		if va == vb {
			seg = f(va)
		} else {
			p := fmt.Sprintf("((t-%s)/%s)", f(a.t), f(b.t-a.t))
			seg = fmt.Sprintf("(%s+%s*%s*%s*(3-2*%s))", f(va), f(vb-va), p, p, p)
		}
		out = fmt.Sprintf("if(lt(t,%s),%s,%s)", f(b.t), seg, out)
	}
	return out
}

// FilterGraph returns the FFmpeg filter graph for a spec: [v] is the video
// output and, with narration clips, [a] the audio.
func FilterGraph(s Spec, captionsFile string) string {
	return filterGraph(s, captionsFile, false)
}

// clicks returns the events that clicked somewhere.
func clicks(events []Event) []Event {
	var out []Event
	for _, e := range events {
		if e.Point && e.ClickMS > 0 {
			out = append(out, e)
		}
	}
	return out
}

// ringSize is the click ring image's width and height in pixels.
const ringSize = 96

// ringTime is how long a click ring shows, in seconds.
const ringTime = 0.6

// filterGraph builds the graph; with rings, input 1 is the ring image and
// narration audio starts at input 2.
func filterGraph(s Spec, captionsFile string, rings bool) string {
	ow, oh, w0, h0 := outputSize(s.Aspect, s.ScreenW, s.ScreenH)
	keys := keyframes(s, w0, h0)
	scale := float64(ow) / w0
	z := expr(keys, func(k key) float64 { return k.z * scale })
	cx := expr(keys, func(k key) float64 { return k.cx })
	cy := expr(keys, func(k key) float64 { return k.cy })

	// The frame is scaled by the zoom factor and placed on a fixed-size
	// canvas at a negative offset. (crop can't be used: it keeps the input
	// size from when the graph was configured, so it ignores frames that
	// scale enlarges per frame.)
	x := fmt.Sprintf("-clip((%s)*(%s)-%d,0,%d*(%s)-%d)", cx, z, ow/2, s.ScreenW, z, ow)
	y := fmt.Sprintf("-clip((%s)*(%s)-%d,0,%d*(%s)-%d)", cy, z, oh/2, s.ScreenH, z, oh)
	var b strings.Builder
	fmt.Fprintf(&b, "color=black:s=%dx%d:r=30[bg];", ow, oh)
	src := "[0:v]fps=30,"
	if cl := clicks(s.Events); rings && len(cl) > 0 {
		// One copy of the ring per click, faded in and out at its time,
		// drawn on the screen before zooming so it zooms with the click.
		fmt.Fprintf(&b, "[1:v]format=rgba,split=%d", len(cl))
		for i := range cl {
			fmt.Fprintf(&b, "[r%d]", i)
		}
		b.WriteString(";[0:v]fps=30[s0];")
		for i, c := range cl {
			t := float64(c.ClickMS) / 1000
			fmt.Fprintf(&b, "[r%d]fade=t=in:st=%.3f:d=0.08:alpha=1,fade=t=out:st=%.3f:d=0.3:alpha=1[f%d];", i, t, t+ringTime-0.3, i)
			fmt.Fprintf(&b, "[s%d][f%d]overlay=x=%d:y=%d:enable='between(t,%.3f,%.3f)':eof_action=pass[s%d];",
				i, i, c.X-ringSize/2, c.Y-ringSize/2, t, t+ringTime, i+1)
		}
		src = fmt.Sprintf("[s%d]", len(cl))
	}
	fmt.Fprintf(&b, "%sscale=w='2*ceil(%d*(%s)/2)':h='2*ceil(%d*(%s)/2)':eval=frame:flags=bicubic[z];", src, s.ScreenW, z, s.ScreenH, z)
	fmt.Fprintf(&b, "[bg][z]overlay=x='%s':y='%s':eval=frame:shortest=1,", x, y)
	if captionsFile != "" {
		size := 16
		if oh > ow {
			size = 11 // portrait: libass scales by height, so use a smaller size
		}
		fmt.Fprintf(&b, "subtitles=filename='%s':force_style='FontName=DejaVu Sans,Fontsize=%d,PrimaryColour=&H00FFFFFF,BackColour=&H99000000,BorderStyle=3,Outline=1,Shadow=0,MarginV=24',",
			escapeFilterPath(captionsFile), size)
	}
	b.WriteString("fps=30,format=yuv420p[v]")
	first := 1
	if rings && len(clicks(s.Events)) > 0 {
		first = 2
	}
	if audio := audioClips(s.Clips); len(audio) > 0 {
		var labels strings.Builder
		for i, c := range audio {
			fmt.Fprintf(&b, ";[%d:a]aresample=48000,adelay=%d:all=1[n%d]", i+first, c.AtMS, i)
			fmt.Fprintf(&labels, "[n%d]", i)
		}
		fmt.Fprintf(&b, ";%samix=inputs=%d:normalize=0:duration=longest,apad[a]", labels.String(), len(audio))
	}
	return b.String()
}

// audioClips returns the clips that have audio.
func audioClips(clips []Clip) []Clip {
	var out []Clip
	for _, c := range clips {
		if c.Path != "" {
			out = append(out, c)
		}
	}
	return out
}

// escapeFilterPath quotes a path for use inside a filter option.
func escapeFilterPath(p string) string {
	r := strings.NewReplacer(`\`, `\\\\`, `'`, `'\\\''`, `:`, `\\:`)
	return r.Replace(p)
}

// SRT returns captions for the narration clips.
func SRT(clips []Clip) string {
	ts := func(ms int) string {
		d := time.Duration(ms) * time.Millisecond
		return fmt.Sprintf("%02d:%02d:%02d,%03d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60, ms%1000)
	}
	var b strings.Builder
	n := 0
	for i, c := range clips {
		if strings.TrimSpace(c.Text) == "" {
			continue
		}
		end := c.AtMS + max(c.DurMS, 1500)
		if i+1 < len(clips) && clips[i+1].AtMS < end {
			end = clips[i+1].AtMS
		}
		n++
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", n, ts(c.AtMS), ts(end), strings.TrimSpace(c.Text))
	}
	return b.String()
}

// Args returns the FFmpeg arguments for a spec, writing the filter script
// and captions into s.WorkDir.
func Args(s Spec) ([]string, error) {
	if s.ScreenW == 0 || s.ScreenH == 0 {
		return nil, fmt.Errorf("screen size is not set")
	}
	if err := os.MkdirAll(s.WorkDir, 0o755); err != nil {
		return nil, err
	}
	captions := ""
	if s.Captions {
		if srt := SRT(s.Clips); srt != "" {
			captions = filepath.Join(s.WorkDir, "captions.srt")
			if err := os.WriteFile(captions, []byte(srt), 0o644); err != nil {
				return nil, err
			}
		}
	}
	rings := len(clicks(s.Events)) > 0
	script := filepath.Join(s.WorkDir, "filter.txt")
	if err := os.WriteFile(script, []byte(filterGraph(s, captions, rings)), 0o644); err != nil {
		return nil, err
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", s.Input}
	if rings {
		ring := filepath.Join(s.WorkDir, "click.png")
		if err := writeRing(ring); err != nil {
			return nil, err
		}
		// A still image looped at 30 fps for the whole recording.
		secs := float64(s.DurationMS)/1000 + 1
		args = append(args, "-loop", "1", "-framerate", "30", "-t", fmt.Sprintf("%.3f", secs), "-i", ring)
	}
	audio := audioClips(s.Clips)
	for _, c := range audio {
		args = append(args, "-i", c.Path)
	}
	args = append(args, "-/filter_complex", script, "-map", "[v]")
	if len(audio) > 0 {
		args = append(args, "-map", "[a]", "-c:a", "aac", "-b:a", "160k", "-shortest")
	}
	args = append(args, "-c:v", "libx264", "-preset", "medium", "-crf", "20",
		"-movflags", "+faststart", s.Output)
	return args, nil
}

// Run renders the video.
func Run(ctx context.Context, s Spec) error {
	args, err := Args(s)
	if err != nil {
		return err
	}
	tmp := s.Output + ".part.mp4"
	args[len(args)-1] = tmp
	out, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, lastLines(string(out), 5))
	}
	return os.Rename(tmp, s.Output)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// writeRing draws the click ring: an indigo ring with thin white edges, so
// it stands out on light and dark screens, around a faint indigo fill.
func writeRing(path string) error {
	img := image.NewNRGBA(image.Rect(0, 0, ringSize, ringSize))
	c := float64(ringSize) / 2
	// cover returns how much of the pixel at distance d lies in [r0, r1].
	cover := func(d, r0, r1 float64) float64 {
		return math.Max(0, math.Min(1, math.Min(d-r0+0.5, r1-d+0.5)))
	}
	ring := color.NRGBA{R: 99, G: 102, B: 241}
	for y := 0; y < ringSize; y++ {
		for x := 0; x < ringSize; x++ {
			d := math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c)
			col := cover(d, 30, 38)                          // the coloured ring
			white := cover(d, 38, 40.5) + cover(d, 27.5, 30) // its white edges
			fill := cover(d, 0, 27.5) * 0.18
			a := math.Min(1, col+white+fill)
			if a <= 0 {
				continue
			}
			// Mix colours by coverage: white edges, indigo ring and fill.
			k := (col + fill) / (col + white + fill)
			mix := func(v uint8) uint8 { return uint8(float64(v)*k + 255*(1-k)) }
			img.SetNRGBA(x, y, color.NRGBA{R: mix(ring.R), G: mix(ring.G), B: mix(ring.B), A: uint8(a * 255)})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
