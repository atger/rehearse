# Architecture

rehearse turns a goal written in plain English ("show how to create an invoice") into a polished demo video. An AI agent operates the app in a sandbox, so nobody records their screen.

## Design principles

1. **Never film the agent while it figures things out.** Every demo goes through four phases:
   1. **Rehearse:** the agent operates the app and writes a storyboard (actions, targets, narration).
   2. **Review:** the user edits and approves the storyboard.
   3. **Record:** the storyboard is replayed at a human pace while the screen is recorded. No model calls, so every take is identical.
   4. **Polish:** zoom, narration, captions, export.

   If a replay step fails because the UI changed, the agent repairs only that step, and the demo is recorded again.
2. **One shared action format** (`internal/agent`). Every model adapter translates its output into `agent.Action`. Nothing else knows which model ran.
3. **Structured UI data first, vision as a fallback.** The model receives the visible UI elements as numbered text lines (from the DOM, or the accessibility tree for desktop apps) plus a screenshot. Choosing "element 42" is far more reliable than guessing pixel coordinates, especially for local models. x/y coordinates still work for apps without accessibility data.
4. **Storyboards never store element numbers.** The numbers only live for one screen. The sandbox agent turns each element into a stable selector (test IDs, ARIA role and name, labels) and its position, and replay finds the element by selector.
5. **Easy to run.** One `docker compose up`. Own code in two languages (Go, TypeScript), state in SQLite.

## Components

```
browser / CLI ──▶ app (Go: API, embedded React UI, job queue, agent loop, FFmpeg, SQLite)
                    ├──▶ sandbox (sandbox agent: Chromium or a Linux desktop app on Xvfb, noVNC, recording)
                    ├──▶ windows (optional: Windows VM with the same sandbox agent)
                    ├──▶ vllm / ollama (optional, local models)
                    ├──▶ tts (optional, local narration)
                    └──▶ cloud APIs (optional)
```

| Service | Role |
| --- | --- |
| `app` | Single Go binary: HTTP API, embedded UI, job worker, agent loop, model adapters, FFmpeg rendering, SQLite in `/data` |
| `sandbox` | Xvfb display, noVNC live view (6080), and the sandbox agent (7070, TypeScript): opens the app, reports the screen and UI elements, performs actions, records the screen |
| `windows` | Optional ([docs/windows.md](windows.md)): a Windows VM (dockur/windows, KVM) running the same sandbox agent |
| `vllm` / `ollama` | Optional local models, OpenAI-compatible API |
| `tts` | Optional local narration (Kokoro), OpenAI-compatible speech API |

The sandbox is on its own Docker network: it can reach the internet (the app being demoed) but not the model services.

### Sandbox agent API

The app talks to every sandbox through the same HTTP API (`sandbox/agent`, client in `internal/sandbox`):

| Endpoint | Does |
| --- | --- |
| `GET /health` | Liveness, screen size, whether a session or recording is running |
| `POST /session/open` | Opens a web app in Chromium (`{kind: "web", url}`) or downloads, installs and launches a desktop app (`{kind: "desktop", url, launch}`); returns an observation |
| `GET /session/observe` | Screenshot (PNG) and the numbered UI element list |
| `POST /session/act` | Performs one action, optionally at human pace; returns the target's selector and position and when the action started and ended in the recording |
| `POST /session/close` | Closes the app |
| `POST /record/start`, `/record/stop` | Records the screen with FFmpeg |
| `GET /record/file?name=` | Downloads a finished recording (used for the Windows VM) |

Errors use 422 for a failed action (element not found, a timeout), which the rehearsal treats as a failed step, and 409 when no app is open.

Per platform:

| | Web | Linux desktop | Windows |
| --- | --- | --- | --- |
| Runs the app | Playwright, headed Chromium, CDP full screen | Download, unpack (.AppImage, .deb, .tar.gz, .zip), launch | Download (.msi, .zip, .exe), install or launch |
| UI elements | DOM walk, stable selectors | AT-SPI (`atspi.py`) | UI Automation (`windows.ps1`) |
| Input | Playwright mouse and keyboard | xdotool | Win32 via `windows.ps1` |
| Capture | FFmpeg x11grab | FFmpeg x11grab | FFmpeg gdigrab |

There is no window manager on the Linux display: the app's windows are moved to cover the screen, so recordings show only the app.

## Pipeline

Demo statuses: `queued` → `exploring` → `needs_review` → `record_queued` → `recording` → `rendering` → `ready` (or `failed`; `render_queued` re-renders without recording). The worker (`internal/jobs`) runs one job at a time; jobs interrupted by a restart are queued again.

1. **Rehearse** (`internal/rehearsal`): observe, ask the model for up to 3 actions, perform them, repeat. Failed actions are reported back to the model and never enter the storyboard. Stops when the model says done, after 30 turns, or after 5 failures in a row. Saves `storyboard.yaml` and a screenshot per step.
2. **Narrate** (`internal/tts`): each narration line is spoken through an OpenAI-compatible `/audio/speech` endpoint and cached by voice, model and text. Without a speech server, durations are estimated so captions still work.
3. **Record** (`internal/replay`): opens the app, starts recording, plays each step at a human pace (eased mouse moves, typing at 60 ms per character), and waits after each step for its narration to finish. Writes the event times to `take.json`. If a step fails, `Repair` asks the agent to fix only that step, then the demo is recorded again.
4. **Render** (`internal/render`): one FFmpeg run. The recording is scaled and moved over a canvas with eased keyframes so the camera zooms in on each click and typed field and out again; 9:16 and 1:1 follow the action. Narration clips are placed at their steps, and captions are burned in from an SRT file.

## Model selection

The planner model is chosen in this order (`agent.ResolvePlanner`):

1. A connection saved in the Settings page (keys encrypted with `data/secret.key`)
2. `ANTHROPIC_API_KEY`, then `GEMINI_API_KEY`
3. `MODEL_BASE_URL`: bundled vLLM or Ollama, or any OpenAI-compatible server
4. None: the setup panel explains the options

Self-hosted models are the default; a cloud model is used only when its key is set. A job never switches models partway. All adapters share one system prompt and JSON schema (`internal/agent/prompt.go`).

| Adapter | How it works |
| --- | --- |
| `openai` | Chat completions with a screenshot and the UI element list; JSON-schema structured output. Used for vLLM, Ollama and any OpenAI-compatible server |
| `claude` | Official Go SDK, a `next_actions` tool, cached system prompt; server-side fallbacks on models that support them |
| `gemini` | Gemini's OpenAI-compatible endpoint, through the `openai` adapter |

## Storyboards

A storyboard is the approved script, stored as YAML (`internal/storyboard`, [example](../examples/invoice-demo.yaml)): the app (`kind: web`, `desktop` or `windows`), options (aspect ratio, captions, zoom, pace, voice) and steps. Each step is an `agent.Action` with a selector, a fallback position and a narration line. Unknown fields are rejected so typos surface early. Storyboards can be kept in git and re-recorded with `rehearse record` or the GitHub Action ([docs/ci.md](ci.md)).

## Data

Everything lives in the `/data` volume: `rehearse.db` (SQLite: apps, demos, jobs, settings, usage), `secret.key`, and a folder per demo with its storyboard, screenshots, narration cache, `take.json` and `video.mp4`. Raw recordings are in the shared `recordings` volume. Migrations are append-only (`internal/store`).

## Security

See [SECURITY.md](../SECURITY.md). Defaults: listen on localhost only, password required before exposing it, sandbox isolated from model services, keys encrypted at rest and never returned by the API or logged.
