// Package sandbox is the client for the sandbox agent (sandbox/agent), which
// runs next to the browser and screen inside the sandbox container.
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/atger/rehearse/internal/agent"
)

// Client calls one sandbox agent.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// New returns a Client. Page loads can be slow, so the timeout is generous.
func New(baseURL string) *Client {
	// Opening a desktop app downloads and installs it, which can take minutes.
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{Timeout: 20 * time.Minute}}
}

// Target is where an action landed: a stable selector (when the target was
// an element) and the point that was clicked. While recording, AtMS and
// EndMS give when the action started and finished, in milliseconds since
// the recording started.
type Target struct {
	Selector string `json:"selector,omitempty"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	AtMS     int    `json:"at_ms,omitempty"`
	EndMS    int    `json:"end_ms,omitempty"`
	// ClickMS is when the mouse button went down (0: no click).
	ClickMS int `json:"click_ms,omitempty"`
}

// ActionError is a failed action, reported by the sandbox (element not
// found, timeout). The agent sees it as the step's result and can adapt.
type ActionError struct{ Message string }

func (e *ActionError) Error() string { return e.Message }

type observation struct {
	Screenshot []byte `json:"screenshot"` // base64 in JSON
	UITree     string `json:"ui_tree"`
	URL        string `json:"url"`
	Title      string `json:"title"`
}

func (o observation) toAgent() agent.Observation {
	return agent.Observation{Screenshot: o.Screenshot, UITree: o.UITree, URL: o.URL, Title: o.Title}
}

// Health is the sandbox's state.
type Health struct {
	OK        bool   `json:"ok"`
	Browser   bool   `json:"browser"`
	Recording bool   `json:"recording"`
	Screen    string `json:"screen"`
}

// ScreenSize parses Screen ("1920x1080"), defaulting to 1920x1080.
func (h Health) ScreenSize() (w, h2 int) {
	if _, err := fmt.Sscanf(h.Screen, "%dx%d", &w, &h2); err != nil || w <= 0 || h2 <= 0 {
		return 1920, 1080
	}
	return w, h2
}

// Health checks the sandbox.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	err := c.call(ctx, http.MethodGet, "/health", nil, &h)
	return h, err
}

// Open starts a fresh browser on url and returns the first observation.
// App is what to open in the sandbox: a web app (Kind "web", URL) or a
// desktop app (Kind "desktop", a download URL and/or a launch command). The
// Windows sandbox runs desktop apps; rehearse sends Windows apps there.
type App struct {
	Kind   string `json:"kind"`
	URL    string `json:"url,omitempty"`
	Launch string `json:"launch,omitempty"`
}

// Open starts the app and returns the first observation. Installing a
// desktop app can take minutes.
func (c *Client) Open(ctx context.Context, app App) (agent.Observation, error) {
	if app.Kind == "" {
		app.Kind = "web"
	}
	var o observation
	err := c.call(ctx, http.MethodPost, "/session/open", app, &o)
	return o.toAgent(), err
}

// Observe returns the current screen and UI elements.
func (c *Client) Observe(ctx context.Context) (agent.Observation, error) {
	var o observation
	err := c.call(ctx, http.MethodGet, "/session/observe", nil, &o)
	return o.toAgent(), err
}

// Act performs one action. human makes the mouse glide and typing paced,
// for recording. A failed action returns an *ActionError.
func (c *Client) Act(ctx context.Context, a agent.Action, human bool) (Target, error) {
	var out struct {
		Target *Target `json:"target"`
		AtMS   int     `json:"at_ms"`
		EndMS  int     `json:"end_ms"`
		Click  int     `json:"click_ms"`
	}
	err := c.call(ctx, http.MethodPost, "/session/act", map[string]any{"action": a, "human": human}, &out)
	if err != nil {
		return Target{}, err
	}
	t := Target{}
	if out.Target != nil {
		t = *out.Target
	}
	t.AtMS, t.EndMS, t.ClickMS = out.AtMS, out.EndMS, out.Click
	return t, nil
}

// Close closes the browser.
func (c *Client) Close(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/session/close", nil, nil)
}

// StartRecording starts recording the screen and returns the file name.
func (c *Client) StartRecording(ctx context.Context) (string, error) {
	var out struct{ File string }
	err := c.call(ctx, http.MethodPost, "/record/start", nil, &out)
	return out.File, err
}

// StopRecording stops recording and returns the file name.
func (c *Client) StopRecording(ctx context.Context) (string, error) {
	var out struct{ File string }
	err := c.call(ctx, http.MethodPost, "/record/stop", nil, &out)
	return out.File, err
}

// FetchRecording downloads a finished recording to dst. The Windows sandbox
// runs in a VM, so its recordings aren't in the shared recordings volume.
func (c *Client) FetchRecording(ctx context.Context, name, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/record/file?name="+url.QueryEscape(name), nil)
	if err != nil {
		return err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("sandbox: downloading %s: %s", name, res.Status)
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, res.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		buf, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	if res.StatusCode/100 != 2 {
		var e struct{ Error string }
		json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		if res.StatusCode == http.StatusUnprocessableEntity {
			return &ActionError{Message: e.Error}
		}
		return fmt.Errorf("sandbox %s %s: %s", method, path, e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}
