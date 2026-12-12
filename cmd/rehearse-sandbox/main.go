// Command rehearse-sandbox runs inside the sandbox container. It is the only
// part of rehearse that touches the sandbox's display: today it records the
// screen with FFmpeg; input, UI tree and replay are added as the project grows.
//
//	GET  /health          liveness check
//	POST /record/start    start recording the X display to a file
//	POST /record/stop     stop recording and return the file name
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type recorder struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	file    string
	display string
	size    string
	outDir  string
}

func (rc *recorder) start() (string, error) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.cmd != nil {
		return "", errors.New("already recording")
	}
	if err := os.MkdirAll(rc.outDir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("recording-%s.mp4", time.Now().UTC().Format("20060102-150405"))
	path := filepath.Join(rc.outDir, name)
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "warning", "-y",
		"-f", "x11grab", "-video_size", rc.size, "-framerate", "30", "-i", rc.display,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
		path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	rc.cmd, rc.stdin, rc.file = cmd, stdin, name
	return name, nil
}

func (rc *recorder) stop() (string, error) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.cmd == nil {
		return "", errors.New("not recording")
	}
	// "q" asks FFmpeg to finish the file cleanly.
	io.WriteString(rc.stdin, "q")
	rc.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- rc.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			slog.Warn("ffmpeg exited with error", "err", err)
		}
	case <-time.After(15 * time.Second):
		rc.cmd.Process.Kill()
		<-done
	}
	name := rc.file
	rc.cmd, rc.stdin, rc.file = nil, nil, ""
	return name, nil
}

func main() {
	rc := &recorder{
		display: env("DISPLAY", ":99"),
		size:    env("SCREEN_SIZE", "1920x1080"),
		outDir:  env("RECORDINGS_DIR", "/recordings"),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /record/start", func(w http.ResponseWriter, r *http.Request) {
		name, err := rc.start()
		if err != nil {
			reply(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		reply(w, http.StatusOK, map[string]string{"file": name})
	})
	mux.HandleFunc("POST /record/stop", func(w http.ResponseWriter, r *http.Request) {
		name, err := rc.stop()
		if err != nil {
			reply(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		reply(w, http.StatusOK, map[string]string{"file": name})
	})

	addr := env("SANDBOX_ADDR", ":7070")
	slog.Info("rehearse-sandbox listening", "addr", addr, "display", rc.display)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
