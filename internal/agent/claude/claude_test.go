package claude

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/atger/rehearse/internal/agent"
)

func fakeAPI(t *testing.T, reply string, check func(body map[string]any, h http.Header)) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(data, &body)
		if check != nil {
			check(body, r.Header)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, reply)
	}))
}

func TestStepParsesToolCall(t *testing.T) {
	reply := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5",
	 "stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5},
	 "content":[{"type":"tool_use","id":"tu_1","name":"next_actions","input":{"actions":[
	   {"kind":"click","element_id":"3","label":"New invoice","x":0,"y":0,"text":"","narration":"Start a new invoice."}]}}]}`
	srv := fakeAPI(t, reply, func(body map[string]any, h http.Header) {
		if !strings.Contains(h.Get("anthropic-beta"), "server-side-fallback") || body["fallbacks"] != "default" {
			t.Errorf("fallbacks not enabled: beta=%q fallbacks=%v", h.Get("anthropic-beta"), body["fallbacks"])
		}
		if body["model"] != "claude-opus-5-5" {
			t.Errorf("model %v", body["model"])
		}
		msg := body["messages"].([]any)[0].(map[string]any)["content"].([]any)
		if len(msg) != 2 || msg[1].(map[string]any)["type"] != "image" {
			t.Errorf("want text + image, got %v", msg)
		}
		if _, ok := body["tool_choice"]; ok {
			t.Error("tool_choice must not be forced (Opus 5.5 rejects it)")
		}
	})
	defer srv.Close()
	c := New("key", "claude-opus-5-5", option.WithBaseURL(srv.URL))
	acts, err := c.Step(context.Background(), "Create an invoice", nil, agent.Observation{Screenshot: []byte("png"), UITree: "[3] button \"New invoice\""})
	if err != nil {
		t.Fatal(err)
	}
	if len(acts) != 1 || acts[0].Kind != agent.Click || acts[0].ElementID != "3" {
		t.Fatalf("got %+v", acts)
	}
}

func TestStepRefusal(t *testing.T) {
	reply := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"refusal",
	 "usage":{"input_tokens":1,"output_tokens":1},"content":[]}`
	srv := fakeAPI(t, reply, nil)
	defer srv.Close()
	_, err := New("key", "claude-opus-5-5", option.WithBaseURL(srv.URL)).Step(context.Background(), "g", nil, agent.Observation{})
	if err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("want refusal error, got %v", err)
	}
}

func TestNoFallbackForOtherModels(t *testing.T) {
	reply := `{"id":"m","type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":"tool_use",
	 "usage":{"input_tokens":1,"output_tokens":1},"content":[{"type":"tool_use","id":"t","name":"next_actions","input":{"actions":[{"kind":"done"}]}}]}`
	srv := fakeAPI(t, reply, func(body map[string]any, h http.Header) {
		if _, ok := body["fallbacks"]; ok {
			t.Error("fallbacks sent for a model without fallback support")
		}
	})
	defer srv.Close()
	if _, err := New("key", "claude-haiku-5-5", option.WithBaseURL(srv.URL)).Step(context.Background(), "g", nil, agent.Observation{}); err != nil {
		t.Fatal(err)
	}
}
