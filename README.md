# rehearse

**Practice makes perfect demos.** An AI agent rehearses your product, you approve the script, and it records the clean take.

> **Status: early development.** The project structure, API, storyboard format and Docker setup are in place. The rehearsal and recording pipeline is being built; see the [roadmap](#roadmap). Not ready for real use yet.

## How it works

Making a demo video usually means recording, misclicking, and starting over. rehearse works the way a theatre production does:

1. **Rehearsal.** An AI agent opens your web app in a sandboxed browser, clicks around, finds the right path and learns the flow. Its mistakes never reach the video.
2. **Script.** You review the storyboard it wrote: each step, with a screenshot and a narration line. Edit, reorder, approve. You're the director.
3. **Performance.** rehearse replays the approved script at a calm, human pace and records one clean take. No model calls, so every take is identical.
4. **Polish.** Automatic zoom on clicks, a smooth cursor, narration and captions, then export to MP4.

When your product changes, replay the same storyboard to re-record the demo.

## Why rehearse

- **Self-hosted.** Runs on your machine with one `docker compose up`. No account, no cloud service.
- **Bring any model.** Local models through vLLM or Ollama by default, or Claude and Gemini when you set an API key. With local models, nothing leaves your machine.
- **Demos as code.** Storyboards are plain YAML files you can review and keep in git ([example](examples/invoice-demo.yaml)).
- **Open source.** Apache-2.0.

## Quick start

Requirements: Docker with Compose v2.

```bash
git clone https://github.com/atger/rehearse.git
cd rehearse
cp .env.example .env     # then choose a model (below)
docker compose up -d
```

Open <http://localhost:8080>. If port 8080 is already in use, set `REHEARSE_PORT` in `.env` and open that port instead. The setup panel shows whether a model and the sandbox are ready.

### Choose a model

| Option | How | Needs |
| --- | --- | --- |
| Cloud API | Set `ANTHROPIC_API_KEY` in `.env` | Any machine with Docker |
| Ollama in Docker | `docker compose --profile ollama up -d`, then set `MODEL_BASE_URL=http://ollama:11434/v1` and `PLANNER_MODEL` | 16 GB RAM or more; slow on CPU |
| vLLM in Docker | `docker compose --profile vllm up -d`, then set `MODEL_BASE_URL=http://vllm:8000/v1`, `VLLM_MODEL` and `PLANNER_MODEL` | NVIDIA GPU, 16 GB VRAM or more |
| Your own server | Set `MODEL_BASE_URL` to any OpenAI-compatible endpoint | — |

On macOS, Docker can't use the Apple GPU. Run Ollama natively and set `MODEL_BASE_URL=http://host.docker.internal:11434/v1`.

The model must accept images (a vision-language model). Recommended models will be listed here after the first evaluation round.

### Optional services

- `docker compose --profile tts up -d` starts local narration (Kokoro). Set `TTS_BASE_URL=http://tts:8880/v1`.
- The sandbox's live view is at <http://localhost:6080/vnc.html>.

All configuration options are documented in [.env.example](.env.example).

## Architecture

```
browser ──▶ app (Go: API, embedded React UI, job queue, agent loop, FFmpeg, SQLite)
              ├──▶ sandbox (Chromium on Xvfb, Playwright server, noVNC, screen recording)
              ├──▶ vllm / ollama (optional, local models)
              ├──▶ tts (optional, local narration)
              └──▶ cloud APIs (optional)
```

See [docs/architecture.md](docs/architecture.md) for the design.

## Development

Requirements: Go 1.27+, Node.js 22+.

```bash
make test     # Go tests + UI type check
make run      # server on :8080 (no Docker)
make dev      # UI dev server on :5173 with hot reload (run alongside `make run`)
make build    # bin/rehearse with the UI embedded
make help     # all tasks
```

## Roadmap

| Release | Scope |
| --- | --- |
| Before v0.1 | Model check: test candidate models on 10 web flows, pick the recommended default |
| **v0.1** | Web demos: rehearse, storyboard review, replay, automatic zoom, MP4 export |
| v0.2 | Narration, captions, timeline editor, Settings page for models, re-record |
| v0.3 | Linux desktop apps; CLI and GitHub Action to re-record storyboards in CI |
| v0.4 | Windows desktop apps (Windows VM through KVM) |
| Later | macOS apps, parallel sandboxes, multi-user mode, if people ask for them |

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security issue, see [SECURITY.md](SECURITY.md).

## License

[Apache-2.0](LICENSE)
