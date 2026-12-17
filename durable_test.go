package council

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func durablePlan() Plan {
	return Plan{World: "world", ID: "run", Version: 1, MaxTasks: 5, Timeout: time.Minute, Tasks: []Task{task("a"), task("b", "a")}, Rules: "rules1", Scenario: "scenario1", Schema: "schema1", Model: "fake1"}
}
func database(t *testing.T, path string) *Database {
	t.Helper()
	db, err := OpenDatabase(t.Context(), path, func(context.Context, string, string, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}
func TestDurableResume(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	db := database(t, path)
	plan := durablePlan()
	r, err := db.Create(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	provider := fake(func(_ context.Context, e Envelope) (string, error) {
		calls++
		if calls == 1 && e.Task != "a" || calls == 2 && (e.Task != "b" || e.Input != "a") {
			t.Error(e)
		}
		return e.Task, nil
	})
	err = r.Execute(ctx, provider, domain{}, func() Sample {
		if calls > 0 {
			return Sample{}
		}
		return sample()
	})
	if !errors.Is(err, ErrPaused) {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = database(t, path)
	plan.Rules = "changed"
	if _, err = db.Create(ctx, plan); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	resumed, err := db.Resume(ctx, "world", "run")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status()["a"].State != "committed" {
		t.Fatal(resumed.Status())
	}
	if err = resumed.Execute(ctx, provider, domain{}, sample); err != nil {
		t.Fatal(err)
	}
	replay, err := db.Create(ctx, durablePlan())
	if err != nil {
		t.Fatal(err)
	}
	if err = replay.Execute(ctx, nil, nil, nil); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}
func TestDurableAttemptLimit(t *testing.T) {
	ctx := t.Context()
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	r, err := db.Create(ctx, durablePlan())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	p := fake(func(context.Context, Envelope) (string, error) { calls++; return "", nil })
	for range 2 {
		if err = r.Execute(ctx, p, domain{}, sample); !errors.Is(err, ErrBlocked) {
			t.Fatal(err)
		}
		r, err = db.Resume(ctx, "world", "run")
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestBusyRun(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	db1, db2 := database(t, path), database(t, path)
	r, err := db1.Create(ctx, durablePlan())
	if err != nil {
		t.Fatal(err)
	}
	other, err := db2.Resume(ctx, "world", "run")
	if err != nil {
		t.Fatal(err)
	}
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Task == "a" {
			if err := other.Execute(ctx, fake(func(context.Context, Envelope) (string, error) { t.Error("duplicate call"); return "", nil }), domain{}, sample); !errors.Is(err, ErrPaused) {
				t.Error(err)
			}
		}
		return e.Task, nil
	})
	if err = r.Execute(ctx, p, domain{}, sample); err != nil {
		t.Fatal(err)
	}
	if err = other.Execute(ctx, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}
func TestRevokedPlan(t *testing.T) {
	ctx := t.Context()
	grant := true
	db, err := OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(_ context.Context, _, _, id string) bool { return grant || id != "" })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	r, err := db.Create(ctx, durablePlan())
	if err != nil {
		t.Fatal(err)
	}
	grant = false
	if err = r.Execute(ctx, nil, nil, nil); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
}

func TestRejectedPlanDoesNotReserveID(t *testing.T) {
	ctx := t.Context()
	db, err := OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(_ context.Context, _, _, id string) bool { return id != "denied" })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	p := durablePlan()
	p.Tasks[1].ID = "denied"
	if _, err = db.Create(ctx, p); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	p = durablePlan()
	p.Tasks[1].Scope = "\xff"
	if _, err = db.Create(ctx, p); err == nil {
		t.Fatal("invalid scope")
	}
	if _, err = db.Create(ctx, durablePlan()); err != nil {
		t.Fatal(err)
	}
}

func TestDurableCandidateCollision(t *testing.T) {
	ctx := t.Context()
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	plan := durablePlan()
	plan.Tasks[1].Depends = nil
	r, err := db.Create(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Attempt == 1 {
			return "shared", nil
		}
		return e.Task, nil
	})
	if err = r.Execute(ctx, p, domain{}, sample); err != nil {
		t.Fatal(err)
	}
	resumed, err := db.Resume(ctx, plan.World, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := resumed.Status()
	if s["a"].Attempts+s["b"].Attempts != 3 || s["a"].State != "committed" || s["b"].State != "committed" {
		t.Fatal(s)
	}
}
