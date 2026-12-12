# Evals

Sample flows used to compare models before recommending one.

Each flow will be a storyboard-like YAML file with a goal, a public web app URL and a check that tells whether the agent reached the goal. A runner (planned) rehearses each flow with a given model and reports:

- success rate
- steps taken compared with the reference path
- latency and tokens per step

Results go into the README's recommended-models table, so users don't have to guess which model to run.

Contributions of flows for public demo apps are welcome.
