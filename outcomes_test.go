package council

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestCancelSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db := database(t, path)
	plan := durablePlan()
	plan.Tasks = append(plan.Tasks, task("c", "b"))
	r, err := db.Create(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Task == "b" {
			cancel()
		}
		return e.Task, nil
	})
	if err = r.Execute(ctx, p, domain{}, sample); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = database(t, path).Resume(t.Context(), plan.World, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := r.Status()
	if s["a"].State != "committed" || s["b"].State != "cancelled" || s["c"].State != "cancelled" || s["c"].Attempts != 0 {
		t.Fatal(s)
	}
	if err = r.Execute(t.Context(), nil, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRestoreFailureReasons(t *testing.T) {
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	plan := durablePlan()
	r, err := db.Create(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Attempt == 1 {
			return "", errors.New("private provider details")
		}
		return "", nil
	})
	if err = r.Execute(t.Context(), p, domain{}, sample); !errors.Is(err, ErrBlocked) {
		t.Fatal(err)
	}
	resumed, err := db.Resume(t.Context(), plan.World, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	history, err := resumed.AttemptHistory(t.Context(), "a")
	if err != nil || len(history) != 2 || history[1] != "provider" || history[2] != "invalid" {
		t.Fatal(history, err)
	}
	s := resumed.Status()
	if s["a"].Reason != "invalid" || s["b"].Reason != "dependency" {
		t.Fatal(s)
	}
}

func TestCancelFencesOtherDispatcher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db := database(t, path)
	plan := durablePlan()
	r, err := db.Create(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	other, err := database(t, path).Resume(t.Context(), plan.World, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if err := other.Cancel(t.Context()); err != nil {
			t.Error(err)
		}
		return "late", nil
	})
	if err = r.Execute(t.Context(), p, domain{}, sample); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s := r.Status(); s["a"].State != "cancelled" || s["a"].Attempts != 1 {
		t.Fatal(s)
	}
}

func TestDeniedCancelLeavesRunExecutable(t *testing.T) {
	ctx := t.Context()
	denied := false
	db, err := OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(_ context.Context, _, _, id string) bool { return !denied || id != "b" })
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
	denied = true
	if err = r.Cancel(ctx); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	denied = false
	if err = r.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil }), domain{}, sample); err != nil {
		t.Fatal(err)
	}
	history, err := r.AttemptHistory(ctx, "a")
	if err != nil || history[1] != "committed" {
		t.Fatal(history, err)
	}
}

func TestCancelPreservesExhaustedFailure(t *testing.T) {
	ctx := t.Context()
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	plan := durablePlan()
	r, err := db.Create(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, fake(func(context.Context, Envelope) (string, error) { return "", nil }), domain{}, sample); !errors.Is(err, ErrBlocked) {
		t.Fatal(err)
	}
	if err = r.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	r, err = db.Resume(ctx, plan.World, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := r.Status(); s["a"].Reason != "invalid" || s["b"].Reason != "dependency" {
		t.Fatal(s)
	}
}

func TestCancelledBeforeRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db := database(t, path)
	plan := durablePlan()
	r, err := db.Create(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = r.Execute(ctx, nil, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, err := database(t, path).Resume(t.Context(), plan.World, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := resumed.Status(); s["a"].State != "cancelled" || s["b"].State != "cancelled" {
		t.Fatal(s)
	}
}
