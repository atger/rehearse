# Security policy

## Reporting a vulnerability

Please don't open a public issue for security problems. Report them privately through GitHub: **Security > Report a vulnerability** on this repository.

Include what you found, how to reproduce it, and the version or commit you tested. You'll get an acknowledgement within a week.

## Design notes

rehearse is a self-hosted, single-user tool. Its defaults:

- The web UI and API listen on `127.0.0.1` only. Before exposing rehearse to other machines, set `APP_PASSWORD` and put it behind a reverse proxy with HTTPS.
- The sandbox container runs the app being demoed. It has internet access but is on a separate Docker network from the model services, and the Docker socket is never mounted into it.
- API keys come from `.env` or the Settings page and are never returned by the API or written to logs. Keys saved in Settings are encrypted (AES-GCM) with `secret.key` in the data volume, created on first start with owner-only permissions. Anyone who can read the data volume can read the keys; protect it like `.env`.
- Desktop apps are downloaded and run inside the sandbox as an unprivileged user. Only add download URLs you trust: the sandbox has internet access.
- The noVNC live view is published on `127.0.0.1:6080` without a password, and the Windows VM's viewer on `127.0.0.1:8006`. Don't publish those ports to other machines.
- The sandbox agent (port 7070) has no authentication and is not published; only the app reaches it, over the internal Docker network.
