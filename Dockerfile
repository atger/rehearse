# rehearse app image: Go server with the React UI embedded, plus FFmpeg.

# --- UI ---
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# --- Go ---
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist/ internal/webui/dist/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build \
      -ldflags "-s -w -X github.com/atger/rehearse/internal/version.Version=${VERSION}" \
      -o /out/rehearse ./cmd/rehearse

# --- Runtime ---
FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates ffmpeg fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 10001 rehearse \
 && mkdir -p /data && chown rehearse /data
COPY --from=build /out/rehearse /usr/local/bin/rehearse
USER rehearse
ENV REHEARSE_ADDR=0.0.0.0:8080 \
    REHEARSE_DATA_DIR=/data \
    REHEARSE_IN_CONTAINER=1
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD ["rehearse", "healthcheck"]
ENTRYPOINT ["rehearse"]
CMD ["serve"]
