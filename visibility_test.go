package council

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type visibleDomain struct {
	domain
	t *testing.T
}

func (d visibleDomain) Context(task Task, facts map[string]string) (string, error) {
	if task.ID == "answer" {
		if !maps.Equal(facts, map[string]string{"own": "own", "shared": "shared"}) || len(task.Depends) != 2 {
			d.t.Error("unfiltered context", facts, task.Depends)
		}
		return facts["own"] + facts["shared"], nil
	}
	return "", nil
}

func scopedPlan() Plan {
	p := durablePlan()
	p.Version = 2
	p.Tasks = []Task{task("own"), task("shared"), task("private"), task("future"), task("answer", "own", "shared", "private", "future")}
	for i := range p.Tasks {
		p.Tasks[i].Actor = "A"
		p.Tasks[i].At = 5
	}
	p.Tasks[1].Actor = "B"
	p.Tasks[1].Public = true
	p.Tasks[2].Actor = "B"
	p.Tasks[3].At = 6
	return p
}

func TestVisibility(t *testing.T) {
	ctx := t.Context()
	p := scopedPlan()
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	_, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Tasks[4].Actor = "B"
	if _, err = db.Create(ctx, p); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	r, err := db.Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Task == "answer" && e.Input != "ownshared" {
			t.Error(e)
		}
		return e.Task, nil
	}), visibleDomain{domain{}, t}, sample); err != nil {
		t.Fatal(err)
	}
	p.Version = 1
	if _, err = New(p); err == nil {
		t.Fatal("silent downgrade")
	}
	p.Version = 2
	p.Tasks[0].Actor = ""
	if _, err = New(p); err == nil {
		t.Fatal("missing actor")
	}
}

func TestReadRevisions(t *testing.T) {
	for _, id := range []string{"a", "hidden", "denied"} {
		t.Run(id, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "state.db")
			var denied atomic.Bool
			db, err := OpenDatabase(ctx, path, func(_ context.Context, _, _, key string) bool { return key != "a" || !denied.Load() })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			p := durablePlan()
			p.Version = 2
			p.Tasks = []Task{task("a"), task("hidden"), task("b", "a", "hidden")}
			p.Tasks[0].Actor = "A"
			p.Tasks[1].Actor = "B"
			p.Tasks[2].Actor = "A"
			r, err := db.Create(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := other.Close(); err != nil {
					t.Error(err)
				}
			})
			err = r.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) {
				if e.Task != "b" {
					return e.Task, nil
				}
				if e.Attempt == 1 {
					if id == "denied" {
						denied.Store(true)
					} else {
						// Fault injection only. The production registry is create-only.
						if _, err := other.Exec("UPDATE facts SET revision=revision+100,value='changed' WHERE op=?", id); err != nil {
							t.Error(err)
						}
					}
				} else if e.Input != "changed" {
					t.Error("stale retry", e)
				}
				return e.Task, nil
			}), domain{}, sample)
			if id == "denied" {
				if !errors.Is(err, ErrDenied) {
					t.Fatal(err)
				}
				denied.Store(false)
				resumed, err := db.Resume(ctx, p.World, p.ID)
				if err != nil || resumed.Status()["b"].State == "committed" {
					t.Fatal("published after denial", err)
				}
				return
			}
			var proof string
			if err := other.QueryRow("SELECT provenance FROM facts WHERE op='b'").Scan(&proof); err != nil || !strings.Contains(proof, `read="a"@`) || strings.Contains(proof, "hidden") {
				t.Fatal(proof, err)
			}
			want := 1
			if id == "a" {
				want = 2
			}
			if err != nil || r.Status()["b"].Attempts != want {
				t.Fatal(err, r.Status())
			}
		})
	}
}

type revokeDomain struct {
	domain
	denied *atomic.Bool
}

func (d revokeDomain) Context(task Task, facts map[string]string) (string, error) {
	if task.ID == "b" {
		d.denied.Store(true)
	}
	return d.domain.Context(task, facts)
}

func TestRevokeBeforeLease(t *testing.T) {
	ctx := t.Context()
	var denied atomic.Bool
	db, err := OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(_ context.Context, _, _, key string) bool { return key != "a" || !denied.Load() })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	p := durablePlan()
	p.Version = 2
	p.Tasks[0].Actor = "A"
	p.Tasks[1].Actor = "A"
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	err = r.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Task != "a" {
			t.Error("dispatched after denial")
		}
		return e.Task, nil
	}), revokeDomain{domain{}, &denied}, sample)
	if !errors.Is(err, ErrDenied) || r.Status()["b"].Attempts != 0 {
		t.Fatal(err, r.Status())
	}
}

type staleDomain struct {
	domain
	db *sql.DB
	t  *testing.T
}

func (d staleDomain) Context(task Task, facts map[string]string) (string, error) {
	if task.ID == "b" && facts["a"] == "a" {
		if _, err := d.db.Exec("UPDATE facts SET revision=revision+100,value='changed' WHERE op='a'"); err != nil {
			d.t.Fatal(err)
		}
		return "", errors.New("stale context")
	}
	return d.domain.Context(task, facts)
}

func TestStaleContextCannotBlock(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	db := database(t, path)
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := other.Close(); err != nil {
			t.Error(err)
		}
	})
	p := durablePlan()
	p.Version = 2
	p.Tasks[0].Actor = "A"
	p.Tasks[1].Actor = "A"
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	provider := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Task == "b" && (e.Input != "changed" || e.Attempt != 1) {
			t.Error(e)
		}
		return e.Task, nil
	})
	if err = r.Execute(ctx, provider, staleDomain{domain{}, other, t}, sample); !errors.Is(err, ErrPaused) {
		t.Fatal(err)
	}
	r, err = db.Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, provider, domain{}, sample); err != nil {
		t.Fatal(err)
	}
}
