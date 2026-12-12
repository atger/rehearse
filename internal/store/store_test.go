package store

import (
	"context"
	"errors"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestAppsAndDemos(t *testing.T) {
	ctx := context.Background()
	s := open(t)

	app, err := s.CreateApp(ctx, App{Name: "Acme", URL: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if app.ID == 0 || app.Kind != "web" {
		t.Fatalf("unexpected app: %+v", app)
	}
	apps, err := s.ListApps(ctx)
	if err != nil || len(apps) != 1 || apps[0].Name != "Acme" {
		t.Fatalf("ListApps = %+v, %v", apps, err)
	}

	demo, err := s.CreateDemo(ctx, app.ID, "Create an invoice")
	if err != nil {
		t.Fatal(err)
	}
	if demo.Status != "queued" {
		t.Errorf("status = %q", demo.Status)
	}
	demos, err := s.ListDemos(ctx)
	if err != nil || len(demos) != 1 {
		t.Fatalf("ListDemos = %+v, %v", demos, err)
	}

	if _, err := s.CreateDemo(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateDemo for a missing app: err = %v, want ErrNotFound", err)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if v, err := s.GetSetting(ctx, "voice"); err != nil || v != "" {
		t.Fatalf("unset setting = %q, %v", v, err)
	}
	for _, v := range []string{"af_heart", "am_adam"} {
		if err := s.SetSetting(ctx, "voice", v); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetSetting(ctx, "voice"); got != v {
			t.Errorf("voice = %q, want %q", got, v)
		}
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		s, err := Open(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
}
