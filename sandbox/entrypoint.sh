#!/usr/bin/env bash
# Starts the sandbox's processes. If any one exits, the container stops and
# Docker restarts it.
set -euo pipefail

Xvfb "$DISPLAY" -screen 0 "${SCREEN_SIZE}x24" -nolisten tcp &

# Wait for the display to be ready.
for _ in $(seq 50); do
  [ -e "/tmp/.X11-unix/X${DISPLAY#:}" ] && break
  sleep 0.1
done

fluxbox >/dev/null 2>&1 &
# VNC listens on localhost only; noVNC (websockify) is the only way in.
x11vnc -display "$DISPLAY" -forever -shared -nopw -localhost -rfbport 5900 -quiet &
websockify --web /usr/share/novnc 6080 localhost:5900 >/dev/null 2>&1 &
playwright run-server --port 3000 --host 0.0.0.0 &
rehearse-sandbox &

wait -n
