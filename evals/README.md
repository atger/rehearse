# Evals

Flows used to compare models before recommending one. Each flow in [flows/](flows/) is a goal on a public demo app plus text that must be on the final screen when the goal is reached:

```yaml
name: internet-login
goal: Log in and show the secure area.
app:
  name: The Internet
  url: https://the-internet.herokuapp.com/login
notes: Log in with username tomsmith and password SuperSecretPassword!
reference_steps: 3
expect:
  - /secure # checked against the UI element list, page title and URL
```

## Running

`rehearse eval` rehearses every flow with the model rehearse is configured with (Settings or `.env`) and prints a table: pass or fail, steps taken against the reference path, model turns, failed actions and seconds per model turn. It talks to the sandbox directly, so run it in the app container, while no demo is being rehearsed or recorded:

```bash
docker compose run --rm -v "$PWD/evals:/evals:ro" app eval /evals/flows
# Another model on the same server:
docker compose run --rm -v "$PWD/evals:/evals:ro" app eval -model qwen3-vl:8b /evals/flows
# One flow, results as JSON:
docker compose run --rm -v "$PWD/evals:/evals" app eval -run login -o /evals/results.json /evals/flows
```

With Colima on macOS, containers only see folders under your home folder, so the `-v` mounts above need the repository there.

Results go into the README's recommended-models table, so users don't have to guess which model to run.

## Adding flows

Use public apps that are meant for testing or demos, and that don't need a real account. Keep `expect` to text that only appears once the goal is done, such as a URL path or a label on the final page. Contributions are welcome.
