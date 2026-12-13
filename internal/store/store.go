// Package store keeps rehearse's state in a single SQLite file under the
// data directory. It uses a pure-Go SQLite driver, so no C toolchain is
// needed to build.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a demo is not in a state that allows the change.
var ErrConflict = errors.New("conflict")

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
	// 2: demo progress, video and model; status values gain record_queued,
	// recording, rendering.
	`
ALTER TABLE demos ADD COLUMN video_path TEXT NOT NULL DEFAULT '';
ALTER TABLE demos ADD COLUMN progress   TEXT NOT NULL DEFAULT '';
ALTER TABLE demos ADD COLUMN model_used TEXT NOT NULL DEFAULT '';
CREATE INDEX demos_status ON demos(status, id);
`,
	// 3: desktop apps: the program to launch after installing the download.
	`ALTER TABLE apps ADD COLUMN launch TEXT NOT NULL DEFAULT '';`,
	// 4: the chat about each demo: the request that started it, what the
	// agent understood, and later edits.
	`
CREATE TABLE messages (
  id         INTEGER PRIMARY KEY,
  demo_id    INTEGER NOT NULL REFERENCES demos(id) ON DELETE CASCADE,
  role       TEXT NOT NULL,                    -- user | assistant
  text       TEXT NOT NULL,
  data       TEXT NOT NULL DEFAULT '',         -- JSON details, e.g. the brief
  created_at TEXT NOT NULL
);
CREATE INDEX messages_demo ON messages(demo_id, id);
`,
}

// Demo statuses. A demo moves through them in this order; any step can end
// in StatusFailed, and a failed or ready demo can be queued again.
const (
	StatusQueued       = "queued"        // waiting for a rehearsal
	StatusExploring    = "exploring"     // the agent is rehearsing
	StatusNeedsReview  = "needs_review"  // storyboard waits for the user
	StatusRecordQueued = "record_queued" // approved, waiting to record
	StatusRecording    = "recording"     // replaying and recording
	StatusRenderQueued = "render_queued" // edited after recording, waiting to re-render
	StatusRendering    = "rendering"     // zoom, narration, captions, export
	StatusReady        = "ready"         // video exported
	StatusFailed       = "failed"
)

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
	// Launch is the program to run for a desktop app (optional).
	Launch    string `json:"launch"`
	CreatedAt string `json:"created_at"`
}

// CreateApp inserts an app and returns it with its ID.
func (s *Store) CreateApp(ctx context.Context, a App) (App, error) {
	if a.Kind == "" {
		a.Kind = "web"
	}
	a.CreatedAt = now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO apps (name, kind, url, setup_notes, launch, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		a.Name, a.Kind, a.URL, a.SetupNotes, a.Launch, a.CreatedAt)
	if err != nil {
		return App{}, err
	}
	a.ID, err = res.LastInsertId()
	return a, err
}

// ListApps returns all apps, newest first.
func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, kind, url, setup_notes, launch, created_at FROM apps ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := []App{}
	for rows.Next() {
		var a App
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.URL, &a.SetupNotes, &a.Launch, &a.CreatedAt); err != nil {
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
		`SELECT id, name, kind, url, setup_notes, launch, created_at FROM apps WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.Kind, &a.URL, &a.SetupNotes, &a.Launch, &a.CreatedAt)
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
	VideoPath      string `json:"video_path"`
	// Progress is a short live description ("step 4: Save button").
	Progress  string `json:"progress"`
	ModelUsed string `json:"model_used"`
	Error     string `json:"error"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

const demoColumns = `id, app_id, goal, status, storyboard_path, video_path, progress, model_used, error, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scanDemo(row scanner) (Demo, error) {
	var d Demo
	err := row.Scan(&d.ID, &d.AppID, &d.Goal, &d.Status, &d.StoryboardPath, &d.VideoPath,
		&d.Progress, &d.ModelUsed, &d.Error, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Demo{}, ErrNotFound
	}
	return d, err
}

// CreateDemo inserts a demo in the queued state.
func (s *Store) CreateDemo(ctx context.Context, appID int64, goal string) (Demo, error) {
	return s.CreateDemoWithStatus(ctx, appID, goal, StatusQueued)
}

// CreateDemoWithStatus inserts a demo in the given state (an imported
// storyboard starts in review, not in the rehearsal queue).
func (s *Store) CreateDemoWithStatus(ctx context.Context, appID int64, goal, status string) (Demo, error) {
	if _, err := s.GetApp(ctx, appID); err != nil {
		return Demo{}, err
	}
	d := Demo{AppID: appID, Goal: goal, Status: status, CreatedAt: now()}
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
	rows, err := s.db.QueryContext(ctx, `SELECT `+demoColumns+` FROM demos ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	demos := []Demo{}
	for rows.Next() {
		d, err := scanDemo(rows)
		if err != nil {
			return nil, err
		}
		demos = append(demos, d)
	}
	return demos, rows.Err()
}

// GetDemo returns one demo.
func (s *Store) GetDemo(ctx context.Context, id int64) (Demo, error) {
	return scanDemo(s.db.QueryRowContext(ctx, `SELECT `+demoColumns+` FROM demos WHERE id = ?`, id))
}

// UpdateDemo saves a demo's mutable fields.
func (s *Store) UpdateDemo(ctx context.Context, d Demo) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE demos SET status = ?, storyboard_path = ?, video_path = ?, progress = ?,
		 model_used = ?, error = ?, updated_at = ? WHERE id = ?`,
		d.Status, d.StoryboardPath, d.VideoPath, d.Progress, d.ModelUsed, d.Error, now(), d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetProgress updates a demo's live progress line.
func (s *Store) SetProgress(ctx context.Context, id int64, progress string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE demos SET progress = ?, updated_at = ? WHERE id = ?`, progress, now(), id)
	return err
}

// Transition moves a demo from one status to another, failing with
// ErrConflict when it is not in a from status (another request got there first).
func (s *Store) Transition(ctx context.Context, id int64, to string, from ...string) (Demo, error) {
	d, err := s.GetDemo(ctx, id)
	if err != nil {
		return Demo{}, err
	}
	for _, f := range from {
		if d.Status == f {
			d.Status, d.Error, d.Progress = to, "", ""
			res, err := s.db.ExecContext(ctx,
				`UPDATE demos SET status = ?, error = '', progress = '', updated_at = ? WHERE id = ? AND status = ?`,
				to, now(), id, f)
			if err != nil {
				return Demo{}, err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				return d, nil
			}
		}
	}
	return Demo{}, fmt.Errorf("%w: demo is %s", ErrConflict, d.Status)
}

// ClaimNext moves the oldest demo in status from to status to and returns
// it. ok is false when no demo is waiting.
func (s *Store) ClaimNext(ctx context.Context, from, to string) (d Demo, ok bool, err error) {
	d, err = scanDemo(s.db.QueryRowContext(ctx,
		`UPDATE demos SET status = ?, error = '', progress = '', updated_at = ?
		 WHERE id = (SELECT id FROM demos WHERE status = ? ORDER BY id LIMIT 1)
		 RETURNING `+demoColumns, to, now(), from))
	if errors.Is(err, ErrNotFound) {
		return Demo{}, false, nil
	}
	return d, err == nil, err
}

// RecoverInterrupted puts demos that were running when rehearse stopped back
// in their queue. Call it once at startup.
func (s *Store) RecoverInterrupted(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE demos SET progress = '', updated_at = ?, status = CASE status
		   WHEN ? THEN ? WHEN ? THEN ? ELSE ? END
		 WHERE status IN (?, ?, ?)`,
		now(), StatusExploring, StatusQueued, StatusRecording, StatusRecordQueued, StatusRenderQueued,
		StatusExploring, StatusRecording, StatusRendering)
	return err
}

// DeleteDemo removes a demo.
func (s *Store) DeleteDemo(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM demos WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Job is one run of a demo's pipeline (explore, record).
type Job struct {
	ID         int64  `json:"id"`
	DemoID     int64  `json:"demo_id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	ModelUsed  string `json:"model_used"`
	Error      string `json:"error"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
}

// StartJob records the start of a pipeline run.
func (s *Store) StartJob(ctx context.Context, demoID int64, kind, model string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO jobs (demo_id, kind, status, model_used, started_at) VALUES (?, ?, 'running', ?, ?)`,
		demoID, kind, model, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishJob records the end of a pipeline run; runErr nil means success.
func (s *Store) FinishJob(ctx context.Context, id int64, runErr error) error {
	status, msg := "done", ""
	if runErr != nil {
		status, msg = "failed", runErr.Error()
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET status = ?, error = ?, finished_at = ? WHERE id = ?`, status, msg, now(), id)
	return err
}

// RecordUsage adds token and latency counts for a job.
func (s *Store) RecordUsage(ctx context.Context, jobID int64, connection string, in, out, images, latencyMS int) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO usage (job_id, connection, input_tokens, output_tokens, images, latency_ms) VALUES (?, ?, ?, ?, ?, ?)`,
		jobID, connection, in, out, images, latencyMS)
	return err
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

// UpdateApp saves an app's name, URL and setup notes.
func (s *Store) UpdateApp(ctx context.Context, a App) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE apps SET name = ?, kind = ?, url = ?, setup_notes = ?, launch = ? WHERE id = ?`,
		a.Name, a.Kind, a.URL, a.SetupNotes, a.Launch, a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteApp removes an app and its demos.
func (s *Store) DeleteApp(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FindAppByURL returns the first app with this URL.
func (s *Store) FindAppByURL(ctx context.Context, url string) (App, error) {
	var a App
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, kind, url, setup_notes, launch, created_at FROM apps WHERE url = ? ORDER BY id LIMIT 1`, url).
		Scan(&a.ID, &a.Name, &a.Kind, &a.URL, &a.SetupNotes, &a.Launch, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	return a, err
}

// SetStoryboard attaches a storyboard file to a demo and sets its status.
func (s *Store) SetStoryboard(ctx context.Context, id int64, path, status string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE demos SET storyboard_path = ?, status = ?, error = '', progress = '', updated_at = ? WHERE id = ?`,
		path, status, now(), id)
	return err
}

// Message is one line of the chat about a demo.
type Message struct {
	ID     int64  `json:"id"`
	DemoID int64  `json:"demo_id"`
	Role   string `json:"role"` // user | assistant
	Text   string `json:"text"`
	// Data is optional JSON shown with the message (what was understood,
	// what was changed).
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt string          `json:"created_at"`
}

// AddMessage appends a chat message to a demo.
func (s *Store) AddMessage(ctx context.Context, m Message) (Message, error) {
	m.CreatedAt = now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO messages (demo_id, role, text, data, created_at) VALUES (?, ?, ?, ?, ?)`,
		m.DemoID, m.Role, m.Text, string(m.Data), m.CreatedAt)
	if err != nil {
		return Message{}, err
	}
	m.ID, err = res.LastInsertId()
	return m, err
}

// ListMessages returns a demo's chat, oldest first.
func (s *Store) ListMessages(ctx context.Context, demoID int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, demo_id, role, text, data, created_at FROM messages WHERE demo_id = ? ORDER BY id`, demoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var data string
		if err := rows.Scan(&m.ID, &m.DemoID, &m.Role, &m.Text, &data, &m.CreatedAt); err != nil {
			return nil, err
		}
		if data != "" {
			m.Data = json.RawMessage(data)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
