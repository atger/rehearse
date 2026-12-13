# Contributing to rehearse

Thanks for your interest. rehearse is early, so the most useful contributions right now are:

- trying the quick start and reporting what was confusing or broken
- reports of how well specific models work: run [the evals](evals/) and open an issue with the "Model report" template
- eval flows for public demo apps (`evals/flows`)
- trying Windows support ([docs/windows.md](docs/windows.md)), which hasn't been tested yet
- issues labelled `good first issue`

## Before you start

For anything larger than a small fix, open an issue first so we can agree on the approach. The scope for each release is in the [roadmap](README.md#roadmap); features outside it may wait.

## Setup

Requirements: Go 1.27+, Node.js 22+, FFmpeg, Docker with Compose v2.

```bash
git clone https://github.com/atger/rehearse.git
cd rehearse
make test
make run     # API and UI on http://localhost:8080
make dev     # UI with hot reload on http://localhost:5173 (in a second terminal)
```

## Project layout

| Path | What's there |
| --- | --- |
| `cmd/rehearse` | Server and CLI: `serve`, `rehearse`, `record`, `eval`, `validate` |
| `internal/agent` | Shared action format, `Agent` interface, shared prompt and schema, backend selection |
| `internal/agent/openai`, `claude`, `gemini` | Model adapters |
| `internal/models` | Builds an `Agent` from a backend choice |
| `internal/settings` | Model and speech connections saved from the UI (keys encrypted) |
| `internal/sandbox` | Client for the sandbox agent's HTTP API |
| `internal/rehearsal` | The rehearsal loop: observe, ask the model, act |
| `internal/replay` | Records a storyboard at human pace; repairs failed steps |
| `internal/render` | FFmpeg filter graph: zoom, captions, narration |
| `internal/tts` | OpenAI-compatible speech client |
| `internal/jobs` | Worker that moves demos through rehearse, record and render |
| `internal/storyboard` | Storyboard YAML format |
| `internal/store` | SQLite storage and migrations |
| `internal/server` | HTTP API |
| `internal/webui` | Embeds the built UI |
| `web/` | React UI (TypeScript, Vite) |
| `sandbox/agent` | Sandbox agent (TypeScript): web via Playwright, desktop via AT-SPI/xdotool (Linux) or UI Automation (Windows), screen recording |
| `sandbox/` | Sandbox image; `sandbox/windows` sets up the Windows VM |
| `evals/` | Flows for comparing models |
| `action.yml` | The GitHub Action |
| `docs/` | Design and guides |

## Pull requests

- Keep each PR focused on one change.
- Run `make lint test` before pushing.
- Add or update tests for behaviour changes.
- Update docs and `.env.example` when you add configuration.
- Never edit a released database migration; add a new one.

### Sign your commits (DCO)

Every commit must be signed off to certify the [Developer Certificate of Origin](https://developercertificate.org/):

```bash
git commit -s -m "Describe the change"
```

This adds a `Signed-off-by: Your Name <you@example.com>` line.

## Code style

- Go: `gofmt`, standard library first, small packages, errors wrapped with context.
- TypeScript: strict mode, no unused code.
- Comments explain why, not what.
