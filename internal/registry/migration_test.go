package registry

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpgradeV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO operations VALUES('w','k','a','s',x'00',2,0);
 INSERT INTO facts(world,kind,op,value,provenance) VALUES('w','k','a','saved','model');`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := openTest(t, path)
	var version int
	if err = s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 4 {
		t.Fatal(version, err)
	}
	var value string
	if err = s.db.QueryRow("SELECT value FROM facts WHERE revision=1").Scan(&value); err != nil || value != "saved" {
		t.Fatal(value, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "rollback.db")
	if err = os.WriteFile(restored, backup, 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := sql.Open("sqlite", restored)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := legacy.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err = legacy.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatal(version, err)
	}
	var token int
	if err = legacy.QueryRow("SELECT token,value FROM operations JOIN facts USING(world,kind,op) WHERE revision=1").Scan(&token, &value); err != nil || token != 2 || value != "saved" {
		t.Fatal(token, value, err)
	}
	var integrity string
	if err = legacy.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal(integrity, err)
	}
}

func TestOutcomeFencing(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "state.db"))
	i := request()
	a, err := s.Lease(ctx, i, time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Release(ctx, i, a.Token, "provider", 2); err != nil {
		t.Fatal(err)
	}
	b, err := s.Lease(ctx, i, time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Stop(ctx, []Intent{i}, "context"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if err = s.Stop(ctx, []Intent{i}, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CommitUnique(ctx, i, b.Token, "late", "v1"); !errors.Is(err, ErrCancelled) {
		t.Fatal(err)
	}
	if _, err = s.Lease(ctx, i, time.Minute, 2); !errors.Is(err, ErrCancelled) {
		t.Fatal(err)
	}
	h, err := s.History(ctx, i)
	if err != nil || h[1] != "provider" || h[2] != "cancelled" {
		t.Fatal(h, err)
	}
	s.allow = func(context.Context, Intent) bool { return false }
	if _, err = s.History(ctx, i); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
}
