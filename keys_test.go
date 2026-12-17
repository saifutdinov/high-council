package council

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

type uniqueDomain struct{ versionedDomain }

func (uniqueDomain) UniqueKeys(t Task, value string) ([]UniqueKey, error) {
	return []UniqueKey{{Namespace: "names", Value: strings.ToLower(value)}}, nil
}

func TestKeyedCandidateConflict(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	db := database(t, path)
	p := retryPlan()
	p.Version = 5
	d := uniqueDomain{versionedDomain{domain{}, p.Validator}}
	for _, run := range []string{"one", "two"} {
		p.ID = run
		p.Tasks[0].Scope = run
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		provider := fake(func(_ context.Context, e Envelope) (string, error) {
			if e.Attempt > 1 {
				return "second", nil
			}
			if e.Run == "one" {
				return "same", nil
			}
			return "Same", nil
		})
		if err = r.Execute(ctx, provider, d.versionedDomain, sample); !errors.Is(err, ErrValidator) || r.Status()["a"].Attempts != 0 {
			t.Fatal(err, r.Status())
		}
		if err = r.Execute(ctx, provider, d, sample); err != nil {
			t.Fatal(err)
		}
		if run == "two" {
			h, err := r.AttemptHistory(ctx, "a")
			if err != nil || h[1] != "duplicate" || h[2] != "committed" {
				t.Fatal(h, err)
			}
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		db = database(t, path)
		r, err = db.Resume(ctx, p.World, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Execute(ctx, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
}
