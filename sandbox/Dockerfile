# rehearse sandbox: a virtual display with Chromium (web apps) or a Linux
# desktop app, the rehearse sandbox agent (drives the app, records the
# screen) and a noVNC live view.
#
# PLAYWRIGHT_VERSION must match playwright-core in sandbox/agent/package.json,
# so the browsers in the base image fit the library.
ARG PLAYWRIGHT_VERSION=1.64.1

FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble AS build
WORKDIR /src
COPY sandbox/agent/package.json sandbox/agent/package-lock.json ./
RUN npm ci
COPY sandbox/agent/tsconfig.json ./
COPY sandbox/agent/src ./src
RUN npm run build && npm prune --omit=dev

FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      xvfb x11vnc novnc websockify ffmpeg curl \
      xdotool x11-xserver-utils dbus-x11 at-spi2-core python3-gi gir1.2-atspi-2.0 \
      libgtk-3-0t64 libnss3 libasound2t64 libgbm1 xz-utils bzip2 \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /recordings && chown pwuser /recordings
WORKDIR /opt/rehearse-sandbox
COPY --from=build /src/package.json ./
COPY --from=build /src/node_modules ./node_modules
COPY --from=build /src/dist ./dist
COPY sandbox/agent/atspi.py ./atspi.py
COPY sandbox/entrypoint.sh /usr/local/bin/entrypoint.sh
USER pwuser
ENV DISPLAY=:99 \
    SCREEN_SIZE=1920x1080 \
    RECORDINGS_DIR=/recordings
# 6080 noVNC live view, 7070 sandbox agent
EXPOSE 6080 7070
HEALTHCHECK --interval=15s --timeout=3s CMD curl -fsS http://127.0.0.1:7070/health || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
