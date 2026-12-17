package council

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func councilDB(t *testing.T, path string, allow AuthorizeCouncil) *Database {
	t.Helper()
	db, err := OpenDatabaseWithCouncil(t.Context(), path, func(context.Context, string, string, string) bool { return true }, allow)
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

func TestDecisionRecovery(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	read, write := true, true
	allow := func(_ context.Context, w, r string, writing bool) bool {
		if w != "world" || r != "run" {
			return false
		}
		if writing {
			return write
		}
		return read
	}
	db := councilDB(t, path, allow)
	p := durablePlan()
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	d := Decision{ID: "scope/1", Text: "keep both views", Reason: "разные наблюдатели"}
	first, err := r.RecordDecision(ctx, d)
	if err != nil || first.Revision <= 0 || first.Decision != d {
		t.Fatal(first, err)
	}
	second, err := r.RecordDecision(ctx, Decision{ID: "2", Text: "hold", Reason: "pending review"})
	if err != nil || second.Revision <= first.Revision {
		t.Fatal(second, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = councilDB(t, path, allow)
	r, err = db.Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.RecordDecision(ctx, d)
	if err != nil || again != first {
		t.Fatal(again, err)
	}
	d.Reason = "changed"
	if _, err = r.RecordDecision(ctx, d); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	got, err := r.Decisions(ctx)
	if err != nil || !slices.Equal(got, []DecisionRecord{first, second}) {
		t.Fatal(got, err)
	}
	write = false
	if rec, err := r.RecordDecision(ctx, first.Decision); !errors.Is(err, ErrDenied) || rec.Revision != 0 {
		t.Fatal(rec, err)
	}
	read = false
	if got, err = r.Decisions(ctx); !errors.Is(err, ErrDenied) || len(got) != 0 {
		t.Fatal(got, err)
	}
	legacy, err := database(t, path).Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.Decisions(ctx); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
}

func TestDecisionConcurrentReplay(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	allow := func(context.Context, string, string, bool) bool { return true }
	db := councilDB(t, path, allow)
	p := durablePlan()
	a, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := councilDB(t, path, allow).Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := Decision{ID: "1", Text: "keep", Reason: "consistent"}
	results := make(chan DecisionRecord, 2)
	for _, r := range []*Run{a, b} {
		go func() {
			rec, err := r.RecordDecision(ctx, d)
			if err != nil {
				t.Error(err)
			}
			results <- rec
		}()
	}
	if x, y := <-results, <-results; x != y || x.Revision == 0 {
		t.Fatal(x, y)
	}
	p.ID = "run/other"
	other, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := other.Decisions(ctx); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if _, err = other.RecordDecision(ctx, d); err != nil {
		t.Fatal(err)
	}
}

func TestDecisionBounds(t *testing.T) {
	ctx := t.Context()
	db := councilDB(t, filepath.Join(t.TempDir(), "state.db"), func(context.Context, string, string, bool) bool { return true })
	r, err := db.Create(ctx, durablePlan())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Decision{{}, {ID: "1", Text: strings.Repeat("a", 16384), Reason: "why"}, {ID: strings.Repeat("a", 257), Text: "x", Reason: "why"}, {ID: "1", Text: " ", Reason: "why"}, {ID: "1", Text: "x", Reason: "bad\x00input"}, {ID: "1", Text: "x", Reason: "\xff"}} {
		if _, err = r.RecordDecision(ctx, d); err == nil {
			t.Fatal("invalid accepted")
		}
	}
	for i := range MaxDecisions {
		if _, err = r.RecordDecision(ctx, Decision{ID: strconv.Itoa(i), Text: "x", Reason: "why"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = r.RecordDecision(ctx, Decision{ID: "extra", Text: "x", Reason: "why"}); !errors.Is(err, ErrDecisionLimit) {
		t.Fatal(err)
	}
	if _, err = r.RecordDecision(ctx, Decision{ID: "0", Text: "x", Reason: "why"}); err != nil {
		t.Fatal(err)
	}
}

func TestDecisionPlanAccess(t *testing.T) {
	ctx := t.Context()
	planAccess := true
	allow := func(context.Context, string, string, string) bool { return planAccess }
	logAccess := func(context.Context, string, string, bool) bool { return true }
	db, err := OpenDatabaseWithCouncil(ctx, filepath.Join(t.TempDir(), "state.db"), allow, logAccess)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	p := scopedPlan()
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	d := Decision{ID: "scope", Text: "hold", Reason: "review"}
	if _, err = r.RecordDecision(ctx, d); err != nil {
		t.Fatal(err)
	}
	p.World = "other"
	other, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := other.Decisions(ctx); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	planAccess = false
	if _, err = r.RecordDecision(ctx, d); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	if got, err := r.Decisions(ctx); !errors.Is(err, ErrDenied) || len(got) != 0 {
		t.Fatal(got, err)
	}
}
