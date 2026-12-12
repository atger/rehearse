# Contributing to rehearse

Thanks for your interest. rehearse is early, so the most useful contributions right now are:

- trying the quick start and reporting what was confusing or broken
- reports of how well specific models work (open an issue with the "Model report" template)
- issues labelled `good first issue`

## Before you start

For anything larger than a small fix, open an issue first so we can agree on the approach. The scope for each release is in the [roadmap](README.md#roadmap); features outside it may wait.

## Setup

Requirements: Go 1.27+, Node.js 22+, Docker with Compose v2.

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
| `cmd/rehearse` | Server and CLI entry point |
| `cmd/rehearse-sandbox` | Agent that runs inside the sandbox container |
| `internal/agent` | Shared action format, `Agent` interface, backend selection |
| `internal/agent/openai` | Adapter for OpenAI-compatible servers (vLLM, Ollama, ...) |
| `internal/agent/claude`, `gemini` | Cloud adapters (planned) |
| `internal/storyboard` | Storyboard YAML format |
| `internal/store` | SQLite storage and migrations |
| `internal/server` | HTTP API |
| `internal/webui` | Embeds the built UI |
| `web/` | React UI (TypeScript, Vite) |
| `sandbox/` | Sandbox image |
| `docs/` | Design documents |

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
