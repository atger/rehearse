# Security policy

## Reporting a vulnerability

Please don't open a public issue for security problems. Report them privately through GitHub: **Security > Report a vulnerability** on this repository.

Include what you found, how to reproduce it, and the version or commit you tested. You'll get an acknowledgement within a week.

## Design notes

rehearse is a self-hosted, single-user tool. Its defaults:

- The web UI and API listen on `127.0.0.1` only. Before exposing rehearse to other machines, set `APP_PASSWORD` and put it behind a reverse proxy with HTTPS.
- The sandbox container runs the app being demoed. It has internet access but is on a separate Docker network from the model services, and the Docker socket is never mounted into it.
- API keys come from `.env` or the Settings page and are never returned by the API or written to logs.
- The noVNC live view is published on `127.0.0.1:6080` without a password. Don't publish that port to other machines.
