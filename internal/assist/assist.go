// Package assist turns chat messages into work: a request for a new video
// becomes a Brief (which app, where to start, what story to tell), and a
// message about an existing storyboard becomes an Edit.
//
// The model only fills in a strict JSON form; everything it says is
// checked here before rehearse acts on it.
package assist

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/atger/rehearse/internal/agent"
)

// KnownApp is an app rehearse already has, offered to the model so a new
// request can reuse it.
type KnownApp struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	URL  string `json:"url"`
}

// Brief is what the agent took from a request for a new video.
type Brief struct {
	// AppID is an existing app to reuse, or 0 for a new one.
	AppID   int64  `json:"app_id"`
	AppName string `json:"app_name"`
	// Kind is web, desktop, computer or windows (see store.App).
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Launch string `json:"launch"`
	// Goal is the story, written as an instruction for the agent.
	Goal string `json:"goal"`
	// Notes are app details worth keeping: logins, popups to close.
	Notes string `json:"notes"`
	// Question is set when the request is missing something essential;
	// then nothing is started and the question is shown instead.
	Question string `json:"question"`
}

const briefSystem = `You read a request for a product demo video and fill in a form for rehearse, a tool whose agent operates the product in a sandbox and records the video.

Decide:
- app_id: the id of a known app if the request is about it (same product or same site), else 0.
- app_name: the product's name, short (e.g. "Axon"). Guess it from the site name if not given.
- kind:
  "web" for a web app used in a browser (url = the page to open);
  "computer" when the video should show downloading or installing software on a fresh Linux/Ubuntu computer (url = the download page or site to open first in Firefox);
  "desktop" for a Linux desktop app that should already be installed when the video starts (url = a direct download link of an AppImage, .deb, .tar.gz or .zip, or empty with launch);
  "windows" for a Windows app (url = a direct link to an .exe, .msi or .zip).
  Prefer "computer" whenever the request mentions installing, setup, downloading or a fresh machine. Prefer "web" when only a website is given.
- url: copy it exactly from the request or from the known app; "" if none.
- launch: the program to run for desktop or windows apps if the request names it, else "".
- goal: the story to show, as one or two plain sentences starting with a verb, in the request's language, e.g. "Download Axon for Ubuntu, install it and open it for the first time. Choose Skip for now when it offers to download models." Keep every detail the user asked for; leave out the URL.
- notes: facts the agent needs that are not the story (logins, test data, popups to close); "" if none.
- question: "" normally. Only when the request gives no way to find the product (no URL, no known app, no searchable name), ask one short question.`

// BriefSchema is the strict JSON form for a Brief.
var BriefSchema = object(map[string]any{
	"app_id":   map[string]any{"type": "integer"},
	"app_name": str(),
	"kind":     map[string]any{"type": "string", "enum": []string{"web", "desktop", "computer", "windows"}},
	"url":      str(),
	"launch":   str(),
	"goal":     str(),
	"notes":    str(),
	"question": str(),
})

// ReadBrief asks the model what a request for a new video means.
func ReadBrief(ctx context.Context, m agent.Asker, request string, apps []KnownApp) (Brief, error) {
	known, _ := json.Marshal(apps)
	user := "Known apps (JSON): " + string(known) + "\n\nRequest:\n" + request
	raw, err := m.Ask(ctx, briefSystem, user, BriefSchema)
	if err != nil {
		return Brief{}, err
	}
	var b Brief
	if err := json.Unmarshal([]byte(agent.StripFence(raw)), &b); err != nil {
		return Brief{}, fmt.Errorf("the model's answer is not valid JSON: %w", err)
	}
	return b.Clean(request, apps), nil
}

var urlPattern = regexp.MustCompile(`https?://[^\s<>"')\]]+`)

// Clean checks a brief against the request and known apps: an unknown app
// ID is dropped, a URL the request doesn't contain falls back to the one it
// does, and a missing kind is guessed.
func (b Brief) Clean(request string, apps []KnownApp) Brief {
	b.AppName = strings.TrimSpace(b.AppName)
	b.URL = strings.TrimRight(strings.TrimSpace(b.URL), ".,;")
	b.Goal = strings.TrimSpace(b.Goal)
	b.Notes = strings.TrimSpace(b.Notes)
	b.Launch = strings.TrimSpace(b.Launch)
	b.Question = strings.TrimSpace(b.Question)

	found := urlPattern.FindAllString(request, -1)
	for i := range found {
		found[i] = strings.TrimRight(found[i], ".,;")
	}
	var known *KnownApp
	for i := range apps {
		if apps[i].ID == b.AppID {
			known = &apps[i]
		}
	}
	// A link to another site means another app, even with the same name:
	// the video must start where the user said.
	if known != nil && len(found) > 0 && known.URL != "" && !sameSite(known.URL, found[0]) {
		known = nil
	}
	// A URL must come from the request or the app: models invent links.
	if b.URL != "" && !contains(found, b.URL) && (known == nil || known.URL != b.URL) {
		b.URL = ""
	}
	if b.URL == "" && len(found) > 0 {
		b.URL = found[0]
	}
	if known == nil {
		b.AppID = 0
		// Reuse an app with the same site even if the model missed it.
		for i := range apps {
			if b.URL != "" && sameSite(apps[i].URL, b.URL) && apps[i].Kind == cmpOr(b.Kind, apps[i].Kind) {
				known = &apps[i]
				b.AppID = apps[i].ID
				break
			}
		}
	}
	if known != nil {
		b.AppName, b.Kind = known.Name, known.Kind
		if b.URL == "" {
			b.URL = known.URL
		}
	}
	switch b.Kind {
	case "web", "desktop", "computer", "windows":
	default:
		b.Kind = "web"
	}
	if b.AppName == "" && b.URL != "" {
		b.AppName = siteName(b.URL)
	}
	if b.Goal == "" {
		b.Goal = strings.TrimSpace(urlPattern.ReplaceAllString(request, ""))
	}
	if b.Question == "" {
		switch {
		case b.AppID == 0 && b.Kind == "web" && b.URL == "":
			b.Question = "Which web address should the video start at?"
		case b.AppID == 0 && (b.Kind == "desktop" || b.Kind == "windows") && b.URL == "" && b.Launch == "":
			b.Question = "Where can the app be downloaded? Paste a direct download link."
		}
	}
	return b
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func sameSite(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil || ua.Host == "" {
		return false
	}
	return strings.TrimPrefix(ua.Host, "www.") == strings.TrimPrefix(ub.Host, "www.")
}

// siteName makes an app name from a URL: "https://app.acme.io/x" → "Acme".
func siteName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "App"
	}
	parts := strings.Split(u.Hostname(), ".")
	name := parts[0]
	if len(parts) >= 2 {
		name = parts[len(parts)-2]
	}
	if name == "" {
		return "App"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func str() map[string]any { return map[string]any{"type": "string"} }

// object is a strict JSON Schema object: every property is required and no
// others are allowed, as OpenAI-style strict mode needs.
func object(props map[string]any) map[string]any {
	req := make([]string, 0, len(props))
	for k := range props {
		req = append(req, k)
	}
	sort.Strings(req)
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}
