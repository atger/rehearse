package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/atger/rehearse/internal/storyboard"
)

// remote talks to a running rehearse server, so the CLI uses the same
// sandbox, models and settings as the web UI.
type remote struct {
	base     string
	password string
	http     *http.Client
}

func newRemote(server string) *remote {
	if server == "" {
		server = os.Getenv("REHEARSE_URL")
	}
	if server == "" {
		server = "http://localhost:8080"
	}
	return &remote{
		base:     strings.TrimRight(server, "/"),
		password: os.Getenv("REHEARSE_PASSWORD"),
		http:     &http.Client{Timeout: 10 * time.Minute},
	}
}

func (r *remote) do(ctx context.Context, method, path, contentType string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if r.password != "" {
		req.SetBasicAuth("rehearse", r.password)
	}
	res, err := r.http.Do(req)
	if err != nil {
		return fmt.Errorf("can't reach rehearse at %s (set --server or REHEARSE_URL): %w", r.base, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		var e struct{ Error string }
		data, _ := io.ReadAll(res.Body)
		json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("%s %s: %s", method, path, e.Error)
	}
	switch out := out.(type) {
	case nil:
		return nil
	case io.Writer:
		_, err = io.Copy(out, res.Body)
		return err
	default:
		return json.NewDecoder(res.Body).Decode(out)
	}
}

type remoteDemo struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	Progress string `json:"progress"`
	Error    string `json:"error"`
}

// wait polls a demo until it reaches one of the given statuses or fails.
func (r *remote) wait(ctx context.Context, id int64, until ...string) (remoteDemo, error) {
	last := ""
	for {
		var d remoteDemo
		if err := r.do(ctx, http.MethodGet, fmt.Sprintf("/api/demos/%d", id), "", nil, &d); err != nil {
			return d, err
		}
		line := d.Status
		if d.Progress != "" {
			line += ": " + d.Progress
		}
		if line != last {
			fmt.Fprintln(os.Stderr, "  "+line)
			last = line
		}
		if d.Status == "failed" {
			return d, fmt.Errorf("demo failed: %s", d.Error)
		}
		for _, u := range until {
			if d.Status == u {
				return d, nil
			}
		}
		select {
		case <-ctx.Done():
			return d, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func cliContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	return ctx, func() { cancel(); stop() }
}

// recordCmd records a storyboard file and downloads the video.
func recordCmd(args []string) error {
	fs := flag.NewFlagSet("record", flag.ExitOnError)
	out := fs.String("o", "", "output video file (default: the storyboard name with .mp4)")
	server := fs.String("server", "", "rehearse server URL (default $REHEARSE_URL or http://localhost:8080)")
	writeBack := fs.Bool("write-back", false, "save repaired steps back into the storyboard file")
	keep := fs.Bool("keep", false, "keep the demo in the web UI after downloading")
	timeout := fs.Duration("timeout", 30*time.Minute, "give up after this long")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: rehearse record [flags] STORYBOARD.yaml")
		fs.PrintDefaults()
	}
	fs.Parse(reorderFlags(args, fs))
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	file := fs.Arg(0)
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if _, err := storyboard.Parse(data); err != nil {
		return err
	}
	if *out == "" {
		*out = strings.TrimSuffix(file, filepath.Ext(file)) + ".mp4"
	}
	ctx, cancel := cliContext(*timeout)
	defer cancel()
	r := newRemote(*server)

	var d remoteDemo
	if err := r.do(ctx, http.MethodPost, "/api/demos/import", "application/yaml", data, &d); err != nil {
		return err
	}
	if !*keep {
		defer r.do(context.Background(), http.MethodDelete, fmt.Sprintf("/api/demos/%d", d.ID), "", nil, nil)
	}
	fmt.Fprintf(os.Stderr, "Recording %s (demo %d)\n", file, d.ID)
	if err := r.do(ctx, http.MethodPost, fmt.Sprintf("/api/demos/%d/approve", d.ID), "", nil, nil); err != nil {
		return err
	}
	if d, err = r.wait(ctx, d.ID, "ready"); err != nil {
		return err
	}
	if d.Error != "" {
		fmt.Fprintln(os.Stderr, "note:", d.Error)
	}
	if err := r.download(ctx, fmt.Sprintf("/api/demos/%d/video", d.ID), *out); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Saved", *out)

	if *writeBack {
		var buf bytes.Buffer
		if err := r.do(ctx, http.MethodGet, fmt.Sprintf("/api/demos/%d/storyboard.yaml", d.ID), "", nil, &buf); err != nil {
			return err
		}
		if !bytes.Equal(normalize(buf.Bytes()), normalize(data)) {
			if err := os.WriteFile(file, buf.Bytes(), 0o644); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "Updated", file, "with repaired steps")
		}
	}
	return nil
}

// normalize re-encodes a storyboard so formatting differences don't count as changes.
func normalize(data []byte) []byte {
	sb, err := storyboard.Parse(data)
	if err != nil {
		return data
	}
	out, _ := sb.Marshal()
	return out
}

// rehearseCmd rehearses a goal on an app and writes the storyboard.
func rehearseCmd(args []string) error {
	fs := flag.NewFlagSet("rehearse", flag.ExitOnError)
	appURL := fs.String("url", "", "the web app's URL (required)")
	name := fs.String("name", "", "the app's name (default: its host)")
	out := fs.String("o", "storyboard.yaml", "where to write the storyboard")
	notes := fs.String("notes", "", "notes for the agent, e.g. login details")
	server := fs.String("server", "", "rehearse server URL (default $REHEARSE_URL or http://localhost:8080)")
	timeout := fs.Duration("timeout", 45*time.Minute, "give up after this long")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, `usage: rehearse rehearse -url URL [flags] "GOAL"`)
		fs.PrintDefaults()
	}
	fs.Parse(reorderFlags(args, fs))
	goal := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if *appURL == "" || goal == "" {
		fs.Usage()
		os.Exit(2)
	}
	ctx, cancel := cliContext(*timeout)
	defer cancel()
	r := newRemote(*server)

	var apps []struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	if err := r.do(ctx, http.MethodGet, "/api/apps", "", nil, &apps); err != nil {
		return err
	}
	appID := int64(0)
	for _, a := range apps {
		if a.URL == *appURL {
			appID = a.ID
		}
	}
	if appID == 0 {
		if *name == "" {
			*name = strings.TrimPrefix(strings.TrimPrefix(*appURL, "https://"), "http://")
			*name = strings.SplitN(*name, "/", 2)[0]
		}
		body, _ := json.Marshal(map[string]string{"name": *name, "url": *appURL, "setup_notes": *notes})
		var a struct{ ID int64 }
		if err := r.do(ctx, http.MethodPost, "/api/apps", "application/json", body, &a); err != nil {
			return err
		}
		appID = a.ID
	}
	body, _ := json.Marshal(map[string]any{"app_id": appID, "goal": goal})
	var d remoteDemo
	if err := r.do(ctx, http.MethodPost, "/api/demos", "application/json", body, &d); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Rehearsing (demo %d): %s\n", d.ID, goal)
	if d, err := r.wait(ctx, d.ID, "needs_review"); err != nil {
		return err
	} else if d.Error != "" {
		fmt.Fprintln(os.Stderr, "note:", d.Error)
	}
	if err := r.download(ctx, fmt.Sprintf("/api/demos/%d/storyboard.yaml", d.ID), *out); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Wrote %s. Review it, then: rehearse record %s\n", *out, *out)
	return nil
}

func (r *remote) download(ctx context.Context, path, file string) error {
	tmp := file + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = r.do(ctx, http.MethodGet, path, "", nil, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, file)
}

// reorderFlags lets flags come after positional arguments
// ("rehearse record demo.yaml -o out.mp4").
func reorderFlags(args []string, fs *flag.FlagSet) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			name := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-")
			if f := fs.Lookup(name); f != nil && !strings.Contains(a, "=") {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
					if i+1 < len(args) {
						flags = append(flags, args[i+1])
						i++
					}
				}
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}
