# Architecture

rehearse turns a goal written in plain English ("show how to create an invoice") into a polished demo video. An AI agent operates the app in a sandbox, so nobody records their screen.

## Design principles

1. **Never film the agent while it figures things out.** Every demo goes through four phases:
   1. **Rehearse:** the agent operates the app and writes a storyboard (actions, targets, narration).
   2. **Review:** the user edits and approves the storyboard.
   3. **Record:** the storyboard is replayed at a human pace while the screen is recorded. No model calls; takes can be redone for free.
   4. **Polish:** zoom, cursor smoothing, narration, captions, export.

   If a replay step fails because the UI changed, the agent repairs only that step.
2. **One shared action format** (`internal/agent`). Every model adapter translates its output into `agent.Action`. Nothing else knows which model ran.
3. **Structured UI data first, vision as a fallback.** The model receives the page structure (DOM / accessibility tree) as text with element IDs, plus a screenshot. Choosing "element 42" is far more reliable than guessing pixel coordinates, especially for local models.
4. **Verify every step.** After each action, check that the screen changed as expected; retry or re-plan if not.
5. **Easy to run.** One `docker compose up`. Own code in two languages (Go, TypeScript), state in SQLite.

## Components

```
browser ──▶ app (Go: API, embedded React UI, job queue, agent loop, FFmpeg, SQLite)
              ├──▶ sandbox (Chromium on Xvfb, Playwright server, noVNC, screen recording)
              ├──▶ vllm / ollama (optional, local models)
              ├──▶ tts (optional, local narration)
              └──▶ cloud APIs (optional)
```

| Service | Role |
| --- | --- |
| `app` | Single Go binary: HTTP API, embedded UI, job queue, agent loop, model adapters, FFmpeg rendering, SQLite in `/data` |
| `sandbox` | Chromium on a virtual display, Playwright server (port 3000), noVNC live view (6080), `rehearse-sandbox` agent (7070) for recording |
| `vllm` / `ollama` | Optional local models, OpenAI-compatible API |
| `tts` | Optional local narration (Kokoro), OpenAI-compatible speech API |

The sandbox is on its own Docker network: it can reach the internet (the app being demoed) but not the model services.

## Model selection

The planner model is chosen in this order (`agent.ResolvePlanner`):

1. A connection saved in the Settings page
2. `ANTHROPIC_API_KEY`, then `GEMINI_API_KEY`
3. `MODEL_BASE_URL`: bundled vLLM or Ollama, or any OpenAI-compatible server
4. None: the setup panel explains the options

Self-hosted models are the default; a cloud model is used only when its key is set. A job never switches models partway.

| Adapter | Status | How it works |
| --- | --- | --- |
| `openai` | Working | Chat completions with a screenshot and UI tree; JSON-schema structured output |
| `claude` | Planned | Official Go SDK; browser use toolset for web apps, computer use toolset for desktop apps; tool calls translated into actions |
| `gemini` | Planned (v0.2) | Gemini computer-use model, or vision plus function calling |

**Local models.** v0.1 uses one vision-language model for both planning and finding click targets. A separate grounder model is optional from v0.2. With vLLM, 4-bit (AWQ/GPTQ) planners keep GPU needs low; grounding precision is measured before quantizing a grounder.

## Storyboards

A storyboard is the approved script, stored as YAML (`internal/storyboard`, [example](../examples/invoice-demo.yaml)). Each step is an `agent.Action` plus optional blur regions and pause. Unknown fields are rejected so typos surface early. Storyboards can be kept in git and replayed in CI (v0.3).

## Data

Everything lives in the `/data` volume: `rehearse.db` (SQLite; apps, demos, jobs, settings, usage) plus storyboards, recordings, event logs and exports. Migrations are append-only (`internal/store`).

## Roadmap

| Release | Scope |
| --- | --- |
| Before v0.1 | Model check on 10 web flows; the flows become `evals/` |
| v0.1 | Web demos end to end: rehearse, review, replay, automatic zoom, MP4 |
| v0.2 | Narration, captions, timeline editor, Settings page, Gemini, re-record |
| v0.3 | Linux desktop apps (install from URL); CLI and GitHub Action |
| v0.4 | Windows desktop apps via a KVM-backed Windows VM |
| Later | macOS apps, parallel sandboxes, multi-user mode, by demand |

## Security

See [SECURITY.md](../SECURITY.md). Defaults: listen on localhost only, password required before exposing it, sandbox isolated from model services, keys never returned by the API or logged.
