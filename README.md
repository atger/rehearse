# rehearse

**Practice makes perfect demos.** An AI agent rehearses your product, you approve the script, and it records the clean take.

> **Status: early development.** The full pipeline works end to end for web apps and Linux desktop apps: rehearse, review, record, zoom, narration, captions, MP4. Gemma 4 31B (through the Gemini API) passes all four evaluation flows; other models are untested. Windows support is written but untested. Expect rough edges.

## How it works

Making a demo video usually means recording, misclicking, and starting over. rehearse works the way a theatre production does:

1. **Rehearsal.** An AI agent opens your app in a sandbox (a browser for web apps, a Linux or Windows desktop for desktop apps), clicks around, finds the right path and learns the flow. Its mistakes never reach the video.
2. **Script.** You review the storyboard it wrote: each step, with a screenshot and a narration line. Edit, reorder, approve. You're the director.
3. **Performance.** rehearse replays the approved script at a calm, human pace and records one clean take. No model calls, so every take is identical.
4. **Polish.** Automatic zoom on clicks, a smooth cursor, narration and captions, then export to MP4.

When your product changes, replay the same storyboard to re-record the demo. If a step no longer matches the app, the agent repairs just that step.

## Why rehearse

- **Self-hosted.** Runs on your machine with one `docker compose up`. No account, no cloud service.
- **Bring any model.** Local models through vLLM or Ollama by default, or Claude and Gemini when you set an API key. With local models, nothing leaves your machine.
- **Demos as code.** Storyboards are plain YAML files you can review and keep in git ([example](examples/invoice-demo.yaml)). Re-record them from the command line or in CI ([docs/ci.md](docs/ci.md)).
- **Web and desktop apps.** Web apps, Linux desktop apps installed from a download URL ([docs/desktop-apps.md](docs/desktop-apps.md)), installation videos on a fresh Linux desktop ([docs/installation-videos.md](docs/installation-videos.md)), and Windows apps in a Windows VM ([docs/windows.md](docs/windows.md)).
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

Then:

1. In the chat box, describe the video in your own words, with the link: "Show how to create an invoice on https://app.example.com and send it", or "Show how to download MyApp from https://example.com/download and install it on a fresh Ubuntu computer". rehearse works out the app, where to start and the story, saves the app, and starts rehearsing.
2. The Studio opens. Watch the agent in the live view.
3. Review the storyboard: edit steps by hand, or ask in the chat ("make the narration friendlier", "cut the pause after step 3", "turn captions off"). Approve it.
4. Download the MP4. Ask for more changes and re-render, or record again after your app changes.

> On macOS with Colima, if `docker compose up --build` hangs after the images are built, run it with `COMPOSE_BAKE=false`.

### Choose a model

| Option | How | Needs |
| --- | --- | --- |
| Cloud API | Set `ANTHROPIC_API_KEY` or `GEMINI_API_KEY` in `.env`, or paste a key in Settings | Any machine with Docker |
| Ollama in Docker | `docker compose --profile ollama up -d`, then set `MODEL_BASE_URL=http://ollama:11434/v1` and `PLANNER_MODEL` | 16 GB RAM or more; slow on CPU |
| vLLM in Docker | `docker compose --profile vllm up -d`, then set `MODEL_BASE_URL=http://vllm:8000/v1`, `VLLM_MODEL` and `PLANNER_MODEL` | NVIDIA GPU, 16 GB VRAM or more |
| Your own server | Set `MODEL_BASE_URL` to any OpenAI-compatible endpoint | — |

On macOS, Docker can't use the Apple GPU. Run Ollama natively and set `MODEL_BASE_URL=http://host.docker.internal:11434/v1`.

You can also enter a model server URL, model name and key in the dashboard's **Settings** page, with a button to test the connection. Saved settings override `.env`; keys are stored encrypted and never shown again.

The model must accept images (a vision-language model). Results so far, from `rehearse eval` on the four flows in [evals/flows](evals/flows):

| Model | Where it runs | Flows passed | Seconds per turn | Notes |
| --- | --- | --- | --- | --- |
| `gemma-4-31b-it` | Gemini API (`GEMINI_MODEL=gemma-4-31b-it`) | 4 of 4 | 9–12 | Every flow done in the reference number of steps |
| `qwen3-vl:4b` | Ollama on an 8 GB M3 Mac | 0 of 1 | over 300 | Did not fit in memory next to Docker; needs 16 GB or more |

To add a model, run the evals and open a [model report](.github/ISSUE_TEMPLATE/model_report.md).

### Optional services

- **Narration voice.** With `GEMINI_API_KEY` set, demos are narrated with Gemini's voices automatically. Pick and preview a voice in Settings, or per demo in the storyboard editor. For local narration, `docker compose --profile tts up -d` starts Kokoro; set `TTS_BASE_URL=http://tts:8880/v1` or choose it in Settings. Without narration, videos still get captions.
- The sandbox's live view is at <http://localhost:6080/vnc.html>.

All configuration options are documented in [.env.example](.env.example).

## Architecture

```
browser / CLI ──▶ app (Go: API, embedded React UI, job queue, agent loop, FFmpeg, SQLite)
                    ├──▶ sandbox (sandbox agent: Chromium or a Linux desktop app on Xvfb, noVNC, recording)
                    ├──▶ windows (optional: Windows VM with the same sandbox agent)
                    ├──▶ vllm / ollama (optional, local models)
                    ├──▶ tts (optional, local narration)
                    └──▶ cloud APIs (optional)
```

See [docs/architecture.md](docs/architecture.md) for the design.

## Development

Requirements: Go 1.27+, Node.js 22+, FFmpeg (for the render test).

```bash
make test     # Go tests, UI type check, sandbox agent build
make run      # server on :8080 (no Docker)
make dev      # UI dev server on :5173 with hot reload (run alongside `make run`)
make build    # bin/rehearse with the UI embedded
make help     # all tasks
```

## Roadmap

| Release | Scope | State |
| --- | --- | --- |
| v0.1 | Web demos: rehearse, storyboard review, replay, automatic zoom, MP4 export | Built |
| v0.2 | Narration, captions, storyboard editor, Settings page, Claude and Gemini, re-record and repair | Built |
| v0.3 | Linux desktop apps; CLI and GitHub Action to re-record storyboards in CI | Built |
| v0.4 | Windows apps (Windows VM through KVM) | Built, untested |
| Next | More model results ([evals/](evals/)); first release | In progress |
| Later | macOS apps, parallel sandboxes, multi-user mode, if people ask for them | — |

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security issue, see [SECURITY.md](SECURITY.md).

## License

[Apache-2.0](LICENSE)
