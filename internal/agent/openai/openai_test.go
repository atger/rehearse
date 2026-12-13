package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atger/rehearse/internal/agent"
)

func fakeServer(t *testing.T, reply string, check func(r *http.Request, body map[string]any)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[{"id":"model-a"},{"id":"model-b"}]}`))
		case "/v1/chat/completions":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("bad request body: %v", err)
			}
			if check != nil {
				check(r, body)
			}
			resp := map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}}
			json.NewEncoder(w).Encode(resp)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestStep(t *testing.T) {
	reply := `{"actions":[{"kind":"click","element_id":"42","label":"New invoice button","x":0,"y":0,"text":"","narration":"Click New Invoice to start."}]}`
	srv := fakeServer(t, reply, func(r *http.Request, body map[string]any) {
		if got := r.Header.Get("Authorization"); got != "Bearer key" {
			t.Errorf("Authorization = %q", got)
		}
		if body["model"] != "vl-model" {
			t.Errorf("model = %v", body["model"])
		}
		if _, ok := body["response_format"]; !ok {
			t.Error("response_format missing")
		}
		msgs := body["messages"].([]any)
		user := msgs[1].(map[string]any)["content"].([]any)
		if len(user) != 2 {
			t.Errorf("want text + image parts, got %d", len(user))
		}
		text := user[0].(map[string]any)["text"].(string)
		if !strings.Contains(text, "Goal: Create an invoice") || !strings.Contains(text, "[42] button") {
			t.Errorf("user text missing goal or UI tree:\n%s", text)
		}
	})
	defer srv.Close()

	c := New(srv.URL+"/v1", "key", "vl-model")
	acts, err := c.Step(context.Background(), "Create an invoice", nil, agent.Observation{
		Screenshot: []byte{0x89, 'P', 'N', 'G'},
		UITree:     `[42] button "New invoice"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(acts) != 1 || acts[0].Kind != agent.Click || acts[0].ElementID != "42" {
		t.Fatalf("unexpected actions: %+v", acts)
	}
}

func TestStepRejectsInvalidActions(t *testing.T) {
	srv := fakeServer(t, `{"actions":[{"kind":"click","element_id":"","label":"","x":0,"y":0,"text":"","narration":""}]}`, nil)
	defer srv.Close()
	_, err := New(srv.URL+"/v1", "", "m").Step(context.Background(), "g", nil, agent.Observation{})
	if err == nil {
		t.Fatal("expected an error for a click without a target")
	}
}

func TestParseActionsFenced(t *testing.T) {
	acts, err := agent.ParseActions("```json\n{\"actions\":[{\"kind\":\"done\"}]}\n```")
	if err != nil || len(acts) != 1 || acts[0].Kind != agent.Done {
		t.Fatalf("got %+v, %v", acts, err)
	}
}

func TestListModels(t *testing.T) {
	srv := fakeServer(t, "", nil)
	defer srv.Close()
	ids, err := New(srv.URL+"/v1", "", "").ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "model-a,model-b" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestStepNeedsModel(t *testing.T) {
	if _, err := New("http://unused", "", "").Step(context.Background(), "g", nil, agent.Observation{}); err == nil {
		t.Fatal("expected an error without a model name")
	}
}
