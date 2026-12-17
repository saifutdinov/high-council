package council

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type versionedDomain struct {
	domain
	version string
}

func (d versionedDomain) ValidatorVersion() string { return d.version }

func auditPlan() Plan {
	p := durablePlan()
	p.Version = 3
	p.Validator = "checks/v1"
	p.DecisionIDs = map[string]string{"b": "review"}
	for i := range p.Tasks {
		p.Tasks[i].Actor = "actor"
	}
	return p
}

func TestProvenanceRecovery(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	access := true
	allow := func(context.Context, string, string, bool) bool { return access }
	db := councilDB(t, path, allow)
	p := auditPlan()
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	p.DecisionIDs["b"] = "changed"
	if _, err = db.Create(ctx, p); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	p = auditPlan()
	p.Validator = "other"
	if _, err = db.Create(ctx, p); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	decision, err := r.RecordDecision(ctx, Decision{"review", "private decision", "private reason"})
	if err != nil {
		t.Fatal(err)
	}
	provider := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Task == "a" && e.Input != "" || e.Task == "b" && e.Input != "a" {
			t.Error("unexpected input")
		}
		return e.Task, nil
	})
	if err = r.Execute(ctx, provider, versionedDomain{domain{}, "wrong"}, sample); err == nil || r.Status()["a"].Attempts != 0 {
		t.Fatal(err, r.Status())
	}
	if err = r.Execute(ctx, provider, versionedDomain{domain{}, "checks/v1"}, sample); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = councilDB(t, path, allow)
	resumed, err := db.Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = resumed.Execute(ctx, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	parent, err := resumed.Provenance(ctx, "a")
	if err != nil || parent.Revision <= 0 || len(parent.Facts) != 0 {
		t.Fatal(parent, err)
	}
	got, err := resumed.Provenance(ctx, "b")
	if err != nil || got.Validator != "checks/v1" || got.Attempt != 1 || got.Revision <= parent.Revision || len(got.Facts) != 1 || got.Facts[0] != (Reference{"a", parent.Revision}) || got.Decision != (Reference{"review", decision.Revision}) {
		t.Fatal(got, err)
	}
	access = false
	if proof, err := resumed.Provenance(ctx, "b"); !errors.Is(err, ErrDenied) || proof.Revision != 0 {
		t.Fatal(proof, err)
	}
	if _, err = resumed.Provenance(ctx, "a"); err != nil {
		t.Fatal(err)
	}
}

func TestDecisionFence(t *testing.T) {
	for _, missing := range []bool{true, false} {
		ctx := t.Context()
		var revoked atomic.Bool
		db := councilDB(t, filepath.Join(t.TempDir(), "state.db"), func(context.Context, string, string, bool) bool { return !revoked.Load() })
		r, err := db.Create(ctx, auditPlan())
		if err != nil {
			t.Fatal(err)
		}
		if !missing {
			if _, err = r.RecordDecision(ctx, Decision{"review", "text", "reason"}); err != nil {
				t.Fatal(err)
			}
		}
		err = r.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) {
			if e.Task == "b" {
				revoked.Store(true)
			}
			return e.Task, nil
		}), versionedDomain{domain{}, "checks/v1"}, sample)
		if missing && (!errors.Is(err, ErrDecisionMissing) || revoked.Load()) || !missing && !errors.Is(err, ErrDenied) {
			t.Fatal(missing, err)
		}
		revoked.Store(false)
		if proof, err := r.Provenance(ctx, "b"); err == nil || proof.Revision != 0 {
			t.Fatal(proof, err)
		}
	}
}

func TestMissingDecisionDoesNotStopIndependentWork(t *testing.T) {
	ctx := t.Context()
	db := councilDB(t, filepath.Join(t.TempDir(), "state.db"), func(context.Context, string, string, bool) bool { return true })
	p := auditPlan()
	p.DecisionIDs = map[string]string{"a": "review"}
	p.Tasks[1].Depends = nil
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	provider := fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil })
	d := versionedDomain{domain{}, "checks/v1"}
	if err = r.Execute(ctx, provider, d, sample); !errors.Is(err, ErrDecisionMissing) || r.Status()["b"].State != "committed" || r.Status()["a"].Attempts != 0 {
		t.Fatal(err, r.Status())
	}
	if _, err = r.RecordDecision(ctx, Decision{"review", "ok", "checked"}); err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, provider, d, sample); err != nil || r.Status()["b"].Attempts != 1 {
		t.Fatal(err, r.Status())
	}
}

func TestProofVisibility(t *testing.T) {
	ctx := t.Context()
	allow := true
	db, err := OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(_ context.Context, _, _, id string) bool { return allow || id != "own" })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	p := scopedPlan()
	p.Version = 3
	p.Validator = "v"
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil }), versionedDomain{domain{}, "v"}, sample); err != nil {
		t.Fatal(err)
	}
	proof, err := r.Provenance(ctx, "answer")
	if err != nil || len(proof.Facts) != 2 || proof.Facts[0].ID != "own" || proof.Facts[1].ID != "shared" {
		t.Fatal(proof, err)
	}
	allow = false
	if proof, err = r.Provenance(ctx, "answer"); !errors.Is(err, ErrDenied) || proof.Revision != 0 {
		t.Fatal(proof, err)
	}
}

func TestAuditPlanValidation(t *testing.T) {
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	if _, err := New(auditPlan()); err == nil {
		t.Fatal("v3 requires durable store")
	}
	for _, edit := range []func(*Plan){
		func(p *Plan) { p.Validator = "" },
		func(p *Plan) { p.Version = 2 },
		func(p *Plan) { p.DecisionIDs["other"] = "review" },
		func(p *Plan) { p.DecisionIDs["b"] = " " },
	} {
		p := auditPlan()
		edit(&p)
		if _, err := db.Create(t.Context(), p); err == nil {
			t.Fatal("invalid audit plan")
		}
	}
	if _, err := db.Create(t.Context(), durablePlan()); err != nil {
		t.Fatal(err)
	}
}
