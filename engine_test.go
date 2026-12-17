package council

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

type fake func(context.Context, Envelope) (string, error)

func (f fake) Generate(c context.Context, e Envelope) (string, error) { return f(c, e) }

type domain struct{}

func (domain) Context(t Task, facts map[string]string) (string, error) { return facts["a"], nil }
func (domain) Validate(_ Task, s string) (string, error) {
	if s == "" {
		return "", errors.New("invalid")
	}
	return s, nil
}
func task(id string, deps ...string) Task { return Task{ID: id, Scope: id, Depends: deps, Attempts: 2} }
func run(t *testing.T, tasks ...Task) *Run {
	t.Helper()
	r, err := New(Plan{World: "w", ID: "run", Version: 1, Tasks: tasks, Timeout: time.Second, MaxTasks: 10})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func sample() Sample {
	return Sample{Window: 1, Slots: 3, Control: 1, ContextBytes: 50, Resources: []Resource{{Total: 100, Reserve: 5, Peak: []uint64{25, 50}}}, Rates: []float64{1, 1.5}, Stable: true}
}
func TestOverlap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run(t, task("a"), task("b"), task("c", "a"))
		started := make(chan Envelope, 3)
		release := make(chan struct{})
		p := fake(func(_ context.Context, e Envelope) (string, error) {
			started <- e
			if e.Task == "b" || e.Task == "c" {
				<-release
			}
			return e.Task, nil
		})
		done := make(chan error, 1)
		go func() { done <- r.Execute(t.Context(), p, domain{}, sample) }()
		synctest.Wait()
		if len(started) != 3 {
			t.Fatal("child waited for independent sibling", len(started))
		}
		for range 3 {
			e := <-started
			if e.Task == "c" && e.Input != "a" {
				t.Fatal(e)
			}
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := r.Execute(t.Context(), nil, nil, sample); err != nil {
			t.Fatal(err)
		}
		if len(started) != 0 {
			t.Fatal("replayed")
		}
	})
}
func TestInvalid(t *testing.T) {
	for _, tasks := range [][]Task{{task("a", "b"), task("b", "a")}, {task("a", "x")}, {task("a"), task("a")}} {
		if _, err := New(Plan{World: "w", ID: "r", Version: 1, Tasks: tasks, Timeout: time.Second, MaxTasks: 10}); err == nil {
			t.Fatal(tasks)
		}
	}
}
func TestCollision(t *testing.T) {
	r := run(t, task("a"), task("b"))
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Attempt == 1 {
			return "same", nil
		}
		return e.Task, nil
	})
	if err := r.Execute(t.Context(), p, domain{}, sample); err != nil {
		t.Fatal(err)
	}
	s := r.Status()
	if s["a"].Attempts+s["b"].Attempts != 3 {
		t.Fatal(s)
	}
}
func TestTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run(t, task("a"), task("b"), task("c", "a"))
		p := fake(func(ctx context.Context, e Envelope) (string, error) {
			if e.Task == "a" {
				<-ctx.Done()
			}
			return e.Task, nil
		})
		if !errors.Is(r.Execute(t.Context(), p, domain{}, sample), ErrBlocked) {
			t.Fatal("false success")
		}
		s := r.Status()
		if s["a"].Attempts != 2 || s["a"].Reason != "expired" || s["b"].State != "committed" || s["c"].State != "blocked" {
			t.Fatal(s)
		}
	})
}
func TestBudget(t *testing.T) {
	s := sample()
	if n, _ := s.limit(1); n != 2 {
		t.Fatal("stable gain")
	}
	s.Rates[1] = 0.9
	if n, _ := s.limit(1); n != 1 {
		t.Fatal("no gain")
	}
	s = sample()
	s.Resources[0].Used = 41
	if n, _ := s.limit(2); n != 1 {
		t.Fatal("ceiling")
	}
	s.Resources[0].Reserve = 40
	if n, _ := s.limit(2); n != 0 {
		t.Fatal("reserve")
	}
	r := run(t, task("a"))
	if !errors.Is(r.Execute(t.Context(), nil, nil, func() Sample { return Sample{} }), ErrPaused) {
		t.Fatal("missing telemetry")
	}
	ctx, cancel := context.WithCancel(t.Context())
	p := fake(func(context.Context, Envelope) (string, error) { cancel(); return "late", nil })
	if !errors.Is(r.Execute(ctx, p, domain{}, sample), context.Canceled) || r.Status()["a"].State == "committed" {
		t.Fatal("late commit")
	}
}

func TestPauseResume(t *testing.T) {
	r := run(t, task("a"), task("b", "a"))
	count := 0
	p := fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil })
	err := r.Execute(t.Context(), p, domain{}, func() Sample {
		count++
		s := sample()
		s.Pressure = count > 1
		return s
	})
	if !errors.Is(err, ErrPaused) || r.Status()["b"].Attempts != 0 {
		t.Fatal(err, r.Status())
	}
	if err := r.Execute(t.Context(), p, domain{}, sample); err != nil || r.Status()["a"].Attempts != 1 {
		t.Fatal(err)
	}
}
func TestVisibilityAndOverflow(t *testing.T) {
	r := run(t, task("a"), task("b", "a"), task("c"))
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		if e.Input != "" || e.Task == "b" {
			t.Error("unexpected context or call")
		}
		if e.Task == "a" {
			return "private", nil
		}
		return "c", nil
	})
	err := r.Execute(t.Context(), p, domain{}, func() Sample { s := sample(); s.ContextBytes = 2; s.Slots = 2; return s })
	if !errors.Is(err, ErrBlocked) || r.Status()["b"].Reason != "context" || r.Status()["c"].State != "committed" {
		t.Fatal(err, r.Status())
	}
}
func TestFencing(t *testing.T) {
	r := run(t, task("a"))
	r.set("a", Status{State: "running", Attempts: 2})
	x := result{task: task("a"), token: 1, deadline: time.Now().Add(time.Hour), value: "late"}
	r.finish(t.Context(), domain{}, x)
	if len(r.facts) > 0 {
		t.Fatal("old attempt accepted")
	}
	x.token = 2
	x.value = "winner"
	r.finish(t.Context(), domain{}, x)
	x.value = "replay"
	r.finish(t.Context(), domain{}, x)
	if r.facts["a"] != "winner" {
		t.Fatal(r.facts)
	}
}
func TestWindow(t *testing.T) {
	r := run(t, task("a"))
	s := sample()
	s.Slots = 4
	s.Resources[0].Peak = append(s.Resources[0].Peak, 60)
	s.Rates = append(s.Rates, 2)
	r.admit(Observation{Sample: s}, 0, false)
	r.admit(Observation{Sample: s}, 0, false)
	r.admit(Observation{Sample: s}, 0, false)
	if r.capacity != 2 {
		t.Fatal("reused window", r.capacity)
	}
	s.Window++
	r.admit(Observation{Sample: s}, 0, false)
	if r.capacity != 3 {
		t.Fatal(r.capacity)
	}
}
