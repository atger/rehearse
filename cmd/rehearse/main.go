// Command rehearse runs the rehearse server and CLI.
//
//	rehearse serve                 start the web UI and API (default)
//	rehearse validate FILE.yaml    check a storyboard file
//	rehearse rehearse -url URL "GOAL"   rehearse a goal and write a storyboard
//	rehearse record FILE.yaml      record a storyboard and download the video
//	rehearse eval DIR              score the configured model on eval flows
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
	"github.com/atger/rehearse/internal/jobs"
	"github.com/atger/rehearse/internal/models"
	"github.com/atger/rehearse/internal/sandbox"
	"github.com/atger/rehearse/internal/server"
	"github.com/atger/rehearse/internal/settings"
	"github.com/atger/rehearse/internal/store"
	"github.com/atger/rehearse/internal/storyboard"
	"github.com/atger/rehearse/internal/version"
)

const usage = `rehearse: an AI agent rehearses your app, then records a polished demo video.

Usage:
  rehearse serve                 start the web UI and API (default)
  rehearse validate FILE.yaml    check a storyboard file
  rehearse rehearse -url URL [-o storyboard.yaml] "GOAL"
                                 rehearse a goal and write the storyboard
  rehearse record [-o demo.mp4] [-write-back] FILE.yaml
                                 record a storyboard and download the video
  rehearse eval [-model NAME] evals/flows
                                 score a model on the eval flows (see evals/)
  rehearse version               print the version

The rehearse and record commands use a running rehearse server
($REHEARSE_URL, default http://localhost:8080; $REHEARSE_PASSWORD if set).
Run "rehearse COMMAND -h" for a command's flags.

Server configuration is read from environment variables; see .env.example.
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
	case "record":
		err = recordCmd(os.Args[2:])
	case "rehearse":
		err = rehearseCmd(os.Args[2:])
	case "eval":
		err = evalCmd(os.Args[2:])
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

	set, err := settings.Open(st, cfg)
	if err != nil {
		return err
	}
	planner := set.Planner(ctx)
	log.Info("starting rehearse", "version", version.Version, "addr", cfg.Addr, "data", cfg.DataDir,
		"planner", planner.Kind, "model", planner.Model, "why", planner.Reason)

	worker := jobs.New(jobs.Deps{
		Store:          st,
		Sandbox:        sandbox.New(cfg.SandboxURL),
		WindowsSandbox: windowsSandbox(cfg),
		DataDir:        cfg.DataDir,
		RecordingsDir:  cfg.RecordingsDir,
		Log:            log,
		Planner:        func(ctx context.Context) (agent.Agent, error) { return models.New(set.Planner(ctx)) },
		Speech:         set.Speech,
	})
	workerDone := make(chan struct{})
	go func() { worker.Run(ctx); close(workerDone) }()
	defer func() { <-workerDone }()

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.New(cfg, st, set, worker, log).Handler(),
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

func windowsSandbox(cfg config.Config) *sandbox.Client {
	if cfg.WindowsSandboxURL == "" {
		return nil
	}
	return sandbox.New(cfg.WindowsSandboxURL)
}
