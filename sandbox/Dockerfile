# rehearse sandbox: Chromium on a virtual display, a Playwright server the app
# drives, a noVNC live view, and the rehearse-sandbox agent (screen recording).
#
# PLAYWRIGHT_VERSION must match the Playwright driver used by the app
# (playwright-go v0.6401.0 uses 1.64.1).
ARG PLAYWRIGHT_VERSION=1.64.1

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/rehearse-sandbox ./cmd/rehearse-sandbox
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/rehearse-sandbox ./cmd/rehearse-sandbox

FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble
ARG PLAYWRIGHT_VERSION
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      xvfb x11vnc fluxbox novnc websockify ffmpeg curl \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g playwright@${PLAYWRIGHT_VERSION} \
 && mkdir -p /recordings && chown pwuser /recordings
COPY --from=build /out/rehearse-sandbox /usr/local/bin/rehearse-sandbox
COPY sandbox/entrypoint.sh /usr/local/bin/entrypoint.sh
USER pwuser
ENV DISPLAY=:99 \
    SCREEN_SIZE=1920x1080 \
    RECORDINGS_DIR=/recordings
# 3000 Playwright server, 6080 noVNC live view, 7070 sandbox agent
EXPOSE 3000 6080 7070
HEALTHCHECK --interval=15s --timeout=3s CMD curl -fsS http://127.0.0.1:7070/health || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
