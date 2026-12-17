package council

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestMetricsOutcomes(t *testing.T) {
	t.Parallel()
	r := run(t, task("a"), task("b"), task("c"), task("d", "c"))
	p := fake(func(_ context.Context, e Envelope) (string, error) {
		switch {
		case e.Task == "c":
			return "", nil
		case e.Task != "d" && e.Attempt == 1:
			return "same", nil
		}
		return e.Task, nil
	})
	if err := r.Execute(t.Context(), p, domain{}, sample); !errors.Is(err, ErrBlocked) {
		t.Fatal(err)
	}
	m := r.Metrics()
	if m.Requested != 4 || m.Committed != 2 || m.Blocked != 2 || m.Pending+m.Running+m.Cancelled != 0 {
		t.Fatalf("plan summary: %+v", m)
	}
	if m.Calls != 5 || m.Retries != 2 || m.Accepted != 2 || m.Active != 0 {
		t.Fatalf("work: %+v", m)
	}
	if !maps.Equal(m.Rejected, map[string]int{"duplicate": 1, "invalid": 2}) {
		t.Fatal(m.Rejected)
	}
	m.Rejected["invalid"] = 99
	if r.Metrics().Rejected["invalid"] != 2 {
		t.Fatal("snapshot shares state")
	}
}

// Admission grows one step per result, so calls overlap only after the first one.
func TestMetricsActiveAndProviderTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run(t, task("a"), task("b"), task("c"))
		release := make(chan struct{})
		p := fake(func(_ context.Context, e Envelope) (string, error) {
			time.Sleep(100 * time.Millisecond)
			if e.Task != "a" {
				<-release
			}
			return e.Task, nil
		})
		done := make(chan error, 1)
		go func() { done <- r.Execute(t.Context(), p, slowDomain{}, sample) }()
		time.Sleep(time.Second)
		synctest.Wait()
		if m := r.Metrics(); m.Active != 2 || m.Running != 2 || m.ProviderTime != 100*time.Millisecond {
			t.Fatalf("in flight: %+v", m)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if m := r.Metrics(); m.Active != 0 || m.ProviderTime != 1880*time.Millisecond || m.CommitTime != 30*time.Millisecond {
			t.Fatalf("done: %+v", m)
		}
	})
}

func TestMetricsContextRejection(t *testing.T) {
	t.Parallel()
	r := run(t, task("a"), task("b", "a"))
	p := fake(func(context.Context, Envelope) (string, error) { return "long", nil })
	err := r.Execute(t.Context(), p, domain{}, func() Sample { s := sample(); s.ContextBytes = 2; return s })
	if !errors.Is(err, ErrBlocked) {
		t.Fatal(err)
	}
	if m := r.Metrics(); m.Calls != 1 || m.Blocked != 1 || m.Rejected["context"] != 1 {
		t.Fatalf("%+v", m)
	}
}

// The plan summary is rebuilt from the store; process counters are not persisted.
func TestMetricsAfterResume(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	r, err := db.Create(ctx, durablePlan())
	if err != nil {
		t.Fatal(err)
	}
	p := fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil })
	if err = r.Execute(ctx, p, domain{}, sample); err != nil {
		t.Fatal(err)
	}
	if m := r.Metrics(); m.Committed != 2 || m.Accepted != 2 || m.Calls != 2 {
		t.Fatalf("%+v", m)
	}
	resumed, err := db.Resume(ctx, "world", "run")
	if err != nil {
		t.Fatal(err)
	}
	if m := resumed.Metrics(); m.Requested != 2 || m.Committed != 2 || m.Accepted != 0 || m.Calls != 0 {
		t.Fatalf("%+v", m)
	}
}

type slowDomain struct{ domain }

func (d slowDomain) Validate(t Task, s string) (string, error) {
	time.Sleep(10 * time.Millisecond)
	return d.domain.Validate(t, s)
}

// Unordered reads during dispatch let the race detector check the locking.
func TestMetricsPolledDuringExecute(t *testing.T) {
	t.Parallel()
	r := run(t, task("a"), task("b"), task("c"), task("d"), task("e"), task("f"))
	p := fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil })
	polling, stop, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		_ = r.Metrics()
		close(polling)
		for {
			select {
			case <-stop:
				return
			default:
				_ = r.Metrics()
			}
		}
	}()
	<-polling
	err := r.Execute(t.Context(), p, domain{}, sample)
	close(stop)
	<-stopped
	if err != nil {
		t.Fatal(err)
	}
}

func TestMetricsExpired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run(t, task("a"))
		p := fake(func(ctx context.Context, _ Envelope) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		})
		if err := r.Execute(t.Context(), p, domain{}, sample); !errors.Is(err, ErrBlocked) {
			t.Fatal(err)
		}
		if m := r.Metrics(); m.Calls != 2 || m.Retries != 1 || m.Rejected["expired"] != 2 || m.Blocked != 1 {
			t.Fatalf("%+v", m)
		}
	})
}

func TestMetricsDurableOutcomes(t *testing.T) {
	t.Parallel()
	failing := func(context.CancelFunc) fake {
		return func(context.Context, Envelope) (string, error) { return "", errors.New("down") }
	}
	cancelled := func(cancel context.CancelFunc) fake {
		return func(ctx context.Context, _ Envelope) (string, error) {
			cancel()
			<-ctx.Done()
			return "", ctx.Err()
		}
	}
	succeeding := func(context.CancelFunc) fake {
		return func(_ context.Context, e Envelope) (string, error) { return e.Task, nil }
	}
	onceAdmitted := func() func() Sample {
		n := 0
		return func() Sample {
			n++
			if n > 1 {
				return Sample{}
			}
			return sample()
		}
	}
	always := func() func() Sample { return sample }
	for _, tc := range []struct {
		name     string
		provider func(context.CancelFunc) fake
		observe  func() func() Sample
		want     error
		live     Metrics
		resumed  Metrics
	}{
		{"provider failure", failing, always, ErrBlocked,
			Metrics{Requested: 2, Blocked: 2, Calls: 2, Retries: 1, Rejected: map[string]int{"provider": 2}},
			Metrics{Requested: 2, Blocked: 2}},
		{"cancelled in flight", cancelled, always, context.Canceled,
			Metrics{Requested: 2, Cancelled: 2, Calls: 1},
			Metrics{Requested: 2, Cancelled: 2}},
		{"paused", succeeding, onceAdmitted, ErrPaused,
			Metrics{Requested: 2, Committed: 1, Pending: 1, Calls: 1, Accepted: 1},
			Metrics{Requested: 2, Committed: 1, Pending: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := database(t, filepath.Join(t.TempDir(), "state.db"))
			r, err := db.Create(t.Context(), durablePlan())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err = r.Execute(ctx, tc.provider(cancel), domain{}, tc.observe()); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			resumed, err := db.Resume(t.Context(), "world", "run")
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct{ got, want Metrics }{{r.Metrics(), tc.live}, {resumed.Metrics(), tc.resumed}} {
				got := c.got
				got.ProviderTime, got.CommitTime = 0, 0
				if !reflect.DeepEqual(got, c.want) {
					t.Errorf("got %+v, want %+v", got, c.want)
				}
			}
		})
	}
}
