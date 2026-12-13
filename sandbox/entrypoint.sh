#!/usr/bin/env bash
# Starts the sandbox's processes. If any one exits, the container stops and
# Docker restarts it.
set -euo pipefail

# xkbcomp warnings about unknown keysyms are harmless; keep them out of the logs.
Xvfb "$DISPLAY" -screen 0 "${SCREEN_SIZE}x24" -nolisten tcp 2>/dev/null &

# Wait for the display to be ready.
for _ in $(seq 50); do
  [ -e "/tmp/.X11-unix/X${DISPLAY#:}" ] && break
  sleep 0.1
done

mkdir -p -m 0700 "${XDG_RUNTIME_DIR:-/tmp/runtime-$(id -un)}"

# A session bus and the accessibility bus, so desktop apps expose their UI.
eval "$(dbus-launch --sh-syntax)"
export DBUS_SESSION_BUS_ADDRESS
# Detached, so "wait -n" below only watches the essential processes.
( /usr/libexec/at-spi-bus-launcher --launch-immediately >/dev/null 2>&1 & )

# A large arrow pointer instead of X's default cross, for the desktop and
# any window that doesn't set its own.
xsetroot -xcf "/usr/share/icons/${XCURSOR_THEME:-DMZ-White}/cursors/left_ptr" "${XCURSOR_SIZE:-48}" 2>/dev/null \
  || xsetroot -cursor_name left_ptr 2>/dev/null || true

# No window manager: Chromium's window then covers the whole display, so the
# recording shows only the app.
# VNC listens on localhost only; noVNC (websockify) is the only way in.
x11vnc -display "$DISPLAY" -forever -shared -nopw -localhost -rfbport 5900 -quiet &
websockify --web /usr/share/novnc 6080 localhost:5900 >/dev/null 2>&1 &
node /opt/rehearse-sandbox/dist/server.js &

wait -n
