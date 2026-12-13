package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/assist"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/storyboard"
)

// maxMessage caps a chat message, in bytes.
const maxMessage = 4000

// BriefNote is the data of the assistant's first message: what it took
// from the request that started a demo.
type BriefNote struct {
	App    string `json:"app"`
	AppID  int64  `json:"app_id"`
	NewApp bool   `json:"new_app"`
	Kind   string `json:"kind"`
	URL    string `json:"url,omitempty"`
	Story  string `json:"story"`
	Notes  string `json:"notes,omitempty"`
}

// EditNote is the data of an assistant reply that changed the storyboard.
type EditNote struct {
	Changes  []string `json:"changes,omitempty"`
	Rehearse bool     `json:"rehearse,omitempty"`
}

func (s *Server) chatModel(w http.ResponseWriter, r *http.Request) (agent.Asker, bool) {
	m, err := s.asker(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "no model is set up: choose one in Settings ("+err.Error()+")")
		return nil, false
	}
	return m, true
}

func readMessage(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &in) {
		return "", false
	}
	in.Text = strings.TrimSpace(in.Text)
	switch {
	case in.Text == "":
		writeError(w, http.StatusBadRequest, "write what the video should show")
		return "", false
	case len(in.Text) > maxMessage:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the message is too long (at most %d characters)", maxMessage))
		return "", false
	}
	return in.Text, true
}

// modelError reports a failed model call in words the user can act on.
func (s *Server) modelError(w http.ResponseWriter, err error) {
	s.log.Warn("chat model call failed", "err", err)
	msg := "the model couldn't answer: " + err.Error()
	if se, ok := errors.AsType[*agent.ServiceError](err); ok && se.Retryable() {
		msg = "the model is busy right now; try again in a minute (" + err.Error() + ")"
	}
	writeError(w, http.StatusBadGateway, msg)
}

// start reads a request for a new video, finds or creates the app, and
// queues a rehearsal. A request missing something essential gets a
// question back and starts nothing.
func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	text, ok := readMessage(w, r)
	if !ok {
		return
	}
	m, ok := s.chatModel(w, r)
	if !ok {
		return
	}
	apps, err := s.store.ListApps(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	known := make([]assist.KnownApp, len(apps))
	for i, a := range apps {
		known[i] = assist.KnownApp{ID: a.ID, Name: a.Name, Kind: a.Kind, URL: a.URL}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	b, err := assist.ReadBrief(ctx, m, text, known)
	if err != nil {
		s.modelError(w, err)
		return
	}
	if b.Question != "" {
		writeJSON(w, http.StatusOK, map[string]string{"question": b.Question})
		return
	}

	note := BriefNote{AppID: b.AppID, Kind: b.Kind, URL: b.URL, Story: b.Goal, Notes: b.Notes}
	goal := b.Goal
	if b.AppID != 0 {
		app, err := s.store.GetApp(r.Context(), b.AppID)
		if err != nil {
			s.storeError(w, err)
			return
		}
		note.App, note.Kind = app.Name, app.Kind
		if b.Notes != "" {
			goal += "\n" + b.Notes
		}
	} else {
		app := store.App{Name: b.AppName, Kind: b.Kind, URL: b.URL, Launch: b.Launch, SetupNotes: b.Notes}
		if err := checkApp(&app); err != nil {
			writeJSON(w, http.StatusOK, map[string]string{"question": "I couldn't set up the app: " + err.Error() + ". Can you add the link?"})
			return
		}
		if app, err = s.store.CreateApp(r.Context(), app); err != nil {
			s.internal(w, err)
			return
		}
		note.App, note.AppID, note.NewApp = app.Name, app.ID, true
	}
	demo, err := s.store.CreateDemo(r.Context(), note.AppID, goal)
	if err != nil {
		s.internal(w, err)
		return
	}
	data, _ := json.Marshal(note)
	s.store.AddMessage(r.Context(), store.Message{DemoID: demo.ID, Role: "user", Text: text})
	s.store.AddMessage(r.Context(), store.Message{DemoID: demo.ID, Role: "assistant", Text: "Here's what I took from that. I'm rehearsing it now.", Data: data})
	s.wake()
	writeJSON(w, http.StatusCreated, map[string]any{"demo": demo})
}

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), d.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

// postMessage turns a chat message into storyboard edits.
func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) {
	d, ok := s.demo(w, r)
	if !ok {
		return
	}
	text, ok := readMessage(w, r)
	if !ok {
		return
	}
	if busy(d.Status) {
		writeError(w, http.StatusConflict, "wait until the current step finishes, then ask again")
		return
	}
	if d.StoryboardPath == "" {
		writeError(w, http.StatusConflict, "there is no storyboard to change yet: rehearse first")
		return
	}
	sb, err := storyboard.Load(d.StoryboardPath)
	if err != nil {
		s.internal(w, err)
		return
	}
	m, ok := s.chatModel(w, r)
	if !ok {
		return
	}
	old, _ := s.store.ListMessages(r.Context(), d.ID)
	if len(old) > 8 {
		old = old[len(old)-8:]
	}
	history := make([]string, len(old))
	for i, msg := range old {
		history[i] = msg.Role + ": " + msg.Text
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	e, err := assist.AskEdit(ctx, m, sb, history, text)
	if err != nil {
		s.modelError(w, err)
		return
	}
	before := len(sb.Steps)
	kept, changes := e.Apply(sb)
	if len(changes) > 0 {
		if err := sb.Validate(); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "that change would break the storyboard: "+err.Error())
			return
		}
		if len(kept) != before {
			if err := s.reorderShots(d.ID, kept); err != nil {
				s.internal(w, err)
				return
			}
		}
		if err := sb.Save(d.StoryboardPath); err != nil {
			s.internal(w, err)
			return
		}
	}
	note := EditNote{Changes: changes}
	if goal := strings.TrimSpace(e.Goal); e.Rehearse && goal != "" {
		d.Goal = goal
		if err := s.store.UpdateDemo(r.Context(), d); err != nil {
			s.internal(w, err)
			return
		}
		if d, err = s.store.Transition(r.Context(), d.ID, store.StatusQueued,
			store.StatusNeedsReview, store.StatusReady, store.StatusFailed); err != nil {
			s.storeError(w, err)
			return
		}
		note.Rehearse = true
		s.wake()
	}
	reply := strings.TrimSpace(e.Reply)
	if reply == "" {
		reply = "Done."
		if len(changes) == 0 && !note.Rehearse {
			reply = "I didn't change anything."
		}
	}
	var data json.RawMessage
	if len(note.Changes) > 0 || note.Rehearse {
		data, _ = json.Marshal(note)
	}
	user, err := s.store.AddMessage(r.Context(), store.Message{DemoID: d.ID, Role: "user", Text: text})
	if err != nil {
		s.internal(w, err)
		return
	}
	answer, err := s.store.AddMessage(r.Context(), store.Message{DemoID: d.ID, Role: "assistant", Text: reply, Data: data})
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": []store.Message{user, answer}, "demo": d})
}

// busy reports whether the worker owns the demo right now (queued or
// running), so its storyboard must not change underneath it.
func busy(status string) bool {
	switch status {
	case store.StatusNeedsReview, store.StatusReady, store.StatusFailed:
		return false
	}
	return true
}
