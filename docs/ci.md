# Demos as code: CLI and CI

Storyboards are YAML files, so they can live in your repository next to the code they demo. When the app changes, record them again from the command line or in CI. If a step no longer matches the app, the agent repairs that step (when a model is configured) and the video is recorded anyway.

## CLI

The `rehearse` binary talks to a running rehearse server, so it uses the same sandbox, models and settings as the dashboard. Point it at the server with `REHEARSE_URL` (default `http://localhost:8080`) and, if you set one, `REHEARSE_PASSWORD`.

```bash
# Rehearse a goal and write the storyboard to review:
rehearse rehearse -url https://app.example.com -o demos/invoice.yaml "Show how to create an invoice"

# Record a storyboard and download the video:
rehearse record demos/invoice.yaml -o invoice.mp4

# Save repaired steps back into the file:
rehearse record -write-back demos/invoice.yaml

# Check a storyboard without recording it:
rehearse validate demos/invoice.yaml
```

Without installing anything, run the CLI from the app image:

```bash
docker run --rm --network host -v "$PWD:/work" -w /work -e REHEARSE_URL=http://127.0.0.1:8080 \
  ghcr.io/atger/rehearse:latest record demos/invoice.yaml
```

## GitHub Action

The action starts rehearse in the runner, records every storyboard that matches a pattern, and outputs the video paths.

```yaml
name: Demo videos
on:
  push:
    branches: [main]
    paths: [demos/**]
  workflow_dispatch:

jobs:
  record:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - id: rehearse
        uses: atger/rehearse@v0
        with:
          storyboards: demos/*.yaml
          # Optional: lets the agent repair steps that no longer match the app.
          anthropic-api-key: ${{ secrets.ANTHROPIC_API_KEY }}
      - uses: actions/upload-artifact@v7
        with:
          name: demo-videos
          path: demo-videos/
```

Inputs:

| Input | Default | Meaning |
| --- | --- | --- |
| `storyboards` | `demos/*.yaml` | Storyboards to record (a glob) |
| `output-dir` | `demo-videos` | Where the videos go |
| `version` | `latest` | rehearse image tag |
| `anthropic-api-key`, `gemini-api-key` | | A cloud model for repairs |
| `model-base-url`, `planner-model` | | An OpenAI-compatible model server for repairs |
| `tts-base-url` | | A speech endpoint for narration; without it, videos have captions only |
| `write-back` | `false` | Save repaired steps into the storyboard files (commit them in a later step) |

Without a model, recording still works as long as every step matches the app; a step that doesn't fails the job.

The app under test must be reachable from the sandbox: a public URL, or a server you start on the runner in an earlier step. For the latter, use `http://host.docker.internal:PORT` as the app URL in the storyboard.

The action uses the published images, so it works from the first tagged release.
