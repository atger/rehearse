// Package store keeps rehearse's state in a single SQLite file under the
// data directory. It uses a pure-Go SQLite driver, so no C toolchain is
// needed to build.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

// Open creates the data directory if needed, opens rehearse.db and applies
// migrations.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "rehearse.db")
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer at a time; a single connection avoids
	// "database is locked" errors in a single-user tool.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks the database is usable.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// migrations are applied in order; the index+1 is stored in PRAGMA user_version.
// Never edit a released migration: append a new one.
var migrations = []string{
	`
CREATE TABLE apps (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL,
  kind        TEXT NOT NULL DEFAULT 'web',      -- web | desktop
  url         TEXT NOT NULL DEFAULT '',
  setup_notes TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
CREATE TABLE demos (
  id              INTEGER PRIMARY KEY,
  app_id          INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  goal            TEXT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'queued',
  -- queued | exploring | needs_review | recording | editing | ready | failed
  storyboard_path TEXT NOT NULL DEFAULT '',
  error           TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL
);
CREATE TABLE jobs (
  id          INTEGER PRIMARY KEY,
  demo_id     INTEGER NOT NULL REFERENCES demos(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL,                    -- explore | record | render
  status      TEXT NOT NULL DEFAULT 'queued',   -- queued | running | done | failed
  model_used  TEXT NOT NULL DEFAULT '',
  error       TEXT NOT NULL DEFAULT '',
  started_at  TEXT,
  finished_at TEXT
);
CREATE TABLE model_connections (
  id                INTEGER PRIMARY KEY,
  name              TEXT NOT NULL,
  type              TEXT NOT NULL,              -- openai_compatible | anthropic | gemini
  base_url          TEXT NOT NULL DEFAULT '',
  models_json       TEXT NOT NULL DEFAULT '{}',
  secret_enc        BLOB,
  capabilities_json TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE model_roles (
  role          TEXT PRIMARY KEY,               -- planner | grounder | narration
  connection_id INTEGER NOT NULL REFERENCES model_connections(id) ON DELETE CASCADE
);
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE usage (
  job_id        INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  connection    TEXT NOT NULL,
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  images        INTEGER NOT NULL DEFAULT 0,
  latency_ms    INTEGER NOT NULL DEFAULT 0
);
`,
}

func (s *Store) migrate(ctx context.Context) error {
	var current int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	for i := current; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// App is a product to make demos of.
type App struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	SetupNotes string `json:"setup_notes"`
	CreatedAt  string `json:"created_at"`
}

// CreateApp inserts an app and returns it with its ID.
func (s *Store) CreateApp(ctx context.Context, a App) (App, error) {
	if a.Kind == "" {
		a.Kind = "web"
	}
	a.CreatedAt = now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO apps (name, kind, url, setup_notes, created_at) VALUES (?, ?, ?, ?, ?)`,
		a.Name, a.Kind, a.URL, a.SetupNotes, a.CreatedAt)
	if err != nil {
		return App{}, err
	}
	a.ID, err = res.LastInsertId()
	return a, err
}

// ListApps returns all apps, newest first.
func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, kind, url, setup_notes, created_at FROM apps ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := []App{}
	for rows.Next() {
		var a App
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.URL, &a.SetupNotes, &a.CreatedAt); err != nil {
			return nil, err
		}
		apps = append(apps, a)
	}
	return apps, rows.Err()
}

// GetApp returns one app.
func (s *Store) GetApp(ctx context.Context, id int64) (App, error) {
	var a App
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, kind, url, setup_notes, created_at FROM apps WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.Kind, &a.URL, &a.SetupNotes, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	return a, err
}

// Demo is one video being made.
type Demo struct {
	ID             int64  `json:"id"`
	AppID          int64  `json:"app_id"`
	Goal           string `json:"goal"`
	Status         string `json:"status"`
	StoryboardPath string `json:"storyboard_path"`
	Error          string `json:"error"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// CreateDemo inserts a demo in the queued state.
func (s *Store) CreateDemo(ctx context.Context, appID int64, goal string) (Demo, error) {
	if _, err := s.GetApp(ctx, appID); err != nil {
		return Demo{}, err
	}
	d := Demo{AppID: appID, Goal: goal, Status: "queued", CreatedAt: now()}
	d.UpdatedAt = d.CreatedAt
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO demos (app_id, goal, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		d.AppID, d.Goal, d.Status, d.CreatedAt, d.UpdatedAt)
	if err != nil {
		return Demo{}, err
	}
	d.ID, err = res.LastInsertId()
	return d, err
}

// ListDemos returns all demos, newest first.
func (s *Store) ListDemos(ctx context.Context) ([]Demo, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, app_id, goal, status, storyboard_path, error, created_at, updated_at
		 FROM demos ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	demos := []Demo{}
	for rows.Next() {
		var d Demo
		if err := rows.Scan(&d.ID, &d.AppID, &d.Goal, &d.Status, &d.StoryboardPath, &d.Error, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		demos = append(demos, d)
	}
	return demos, rows.Err()
}

// GetSetting returns a saved setting, or "" if unset.
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSetting saves a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
