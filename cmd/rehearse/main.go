// Command rehearse runs the rehearse server and CLI.
//
//	rehearse serve                 start the web UI and API (default)
//	rehearse validate FILE.yaml    check a storyboard file
//	rehearse healthcheck           exit 0 if the local server answers (for Docker)
//	rehearse version               print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/atger/rehearse/internal/agent"
	"github.com/atger/rehearse/internal/config"
	"github.com/atger/rehearse/internal/server"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/storyboard"
	"github.com/atger/rehearse/internal/version"
)

const usage = `rehearse: an AI agent rehearses your app, then records a polished demo video.

Usage:
  rehearse serve                 start the web UI and API (default)
  rehearse validate FILE.yaml    check a storyboard file
  rehearse version               print the version

Configuration is read from environment variables; see .env.example.
`

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "validate":
		err = validate(os.Args[2:])
	case "healthcheck":
		err = healthcheck()
	case "version", "--version", "-v":
		fmt.Println("rehearse", version.Version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func serve() error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("opening data directory %s: %w", cfg.DataDir, err)
	}
	defer st.Close()

	planner := agent.ResolvePlanner(cfg, nil)
	log.Info("starting rehearse", "version", version.Version, "addr", cfg.Addr, "data", cfg.DataDir,
		"planner", planner.Kind, "model", planner.Model, "why", planner.Reason)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.New(cfg, st, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

func validate(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: rehearse validate FILE.yaml")
	}
	sb, err := storyboard.Load(args[0])
	if err != nil {
		return err
	}
	fmt.Printf("%s: ok (%d steps)\n", args[0], len(sb.Steps))
	return nil
}

func healthcheck() error {
	cfg := config.Load()
	port := cfg.Addr[strings.LastIndex(cfg.Addr, ":")+1:]
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://127.0.0.1:" + port + "/api/health")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned %s", res.Status)
	}
	return nil
}
