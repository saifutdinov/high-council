package council

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func retryPlan() Plan {
	p := auditPlan()
	p.Version = 4
	p.DecisionIDs = nil
	p.Tasks = p.Tasks[:1]
	p.Tasks[0].Attempts = 5
	p.Retry = RetryPolicy{Initial: time.Second, MaxDelay: 2 * time.Second, MaxElapsed: 10 * time.Second}
	return p
}

func TestRetryRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "state.db")
		db := database(t, path)
		p := retryPlan()
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		d := versionedDomain{domain{}, p.Validator}
		calls := 0
		provider := fake(func(c context.Context, e Envelope) (string, error) {
			calls++
			deadline, _ := c.Deadline()
			if !deadline.Equal(start.Add(10 * time.Second)) {
				t.Error(deadline)
			}
			switch calls {
			case 1:
				return "", fmt.Errorf("offline: %w", ErrTransient)
			case 2:
				if dt := time.Since(start); dt < time.Second/2 || dt > time.Second {
					t.Error(dt)
				}
				return "", nil
			default:
				return e.Task, nil
			}
		})
		if err = r.Execute(ctx, provider, d, func() Sample {
			if calls > 0 {
				return Sample{}
			}
			return sample()
		}); !errors.Is(err, ErrPaused) {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		db = database(t, path)
		r, err = db.Resume(ctx, p.World, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Execute(ctx, provider, d, sample); err != nil || calls != 3 || time.Since(start) > time.Second {
			t.Fatal(err, calls, time.Since(start))
		}
		h, err := r.AttemptHistory(ctx, "a")
		if err != nil || h[1] != "provider" || h[2] != "invalid" || h[3] != "committed" {
			t.Fatal(h, err)
		}
	})
}

func TestRetryCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		p := retryPlan()
		db := database(t, filepath.Join(t.TempDir(), "state.db"))
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(100*time.Millisecond, cancel)
		err = r.Execute(ctx, fake(func(context.Context, Envelope) (string, error) { return "", ErrTransient }), versionedDomain{domain{}, p.Validator}, sample)
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		r, err = db.Resume(t.Context(), p.World, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s := r.Status()["a"]; s.State != "cancelled" || s.Attempts != 1 {
			t.Fatal(s)
		}
	})
}

func TestRetryBudgetAndPermanentErrors(t *testing.T) {
	for _, cause := range []error{ErrTransient, ErrDenied, context.Canceled, errors.New("unsupported")} {
		t.Run(cause.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				path := filepath.Join(t.TempDir(), "state.db")
				db := database(t, path)
				p := retryPlan()
				p.Retry.MaxElapsed = 200 * time.Millisecond
				r, err := db.Create(ctx, p)
				if err != nil {
					t.Fatal(err)
				}
				provider := fake(func(context.Context, Envelope) (string, error) { return "", cause })
				d := versionedDomain{domain{}, p.Validator}
				if err = r.Execute(ctx, provider, d, sample); !errors.Is(err, ErrBlocked) {
					t.Fatal(err)
				}
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
				r, err = database(t, path).Resume(ctx, p.World, p.ID)
				if err != nil {
					t.Fatal(err)
				}
				if s := r.Status()["a"]; s.State != "blocked" || s.Attempts != 1 {
					t.Fatal(s)
				}
			})
		})
	}
}

func TestExplicitCancelWakesRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		p := retryPlan()
		db := database(t, filepath.Join(t.TempDir(), "state.db"))
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		time.AfterFunc(100*time.Millisecond, func() {
			if err := r.Cancel(ctx); err != nil {
				t.Error(err)
			}
		})
		err = r.Execute(ctx, fake(func(context.Context, Envelope) (string, error) { return "", ErrTransient }), versionedDomain{domain{}, p.Validator}, sample)
		if !errors.Is(err, context.Canceled) || time.Since(start) != 100*time.Millisecond {
			t.Fatal(err, time.Since(start))
		}
	})
}

func TestRetryTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		p := retryPlan()
		p.Timeout = time.Second
		p.Retry.MaxElapsed = 3 * time.Second
		db := database(t, filepath.Join(t.TempDir(), "state.db"))
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err = r.Execute(ctx, fake(func(c context.Context, _ Envelope) (string, error) { <-c.Done(); return "", c.Err() }), versionedDomain{domain{}, p.Validator}, sample)
		if !errors.Is(err, ErrBlocked) || time.Since(start) != 3*time.Second || r.Status()["a"].Attempts != 2 {
			t.Fatal(err, time.Since(start), r.Status())
		}
	})
}

func TestRetryDeadlineAfterDowntime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "state.db")
		db := database(t, path)
		p := retryPlan()
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		provider := fake(func(context.Context, Envelope) (string, error) { calls++; return "", ErrTransient })
		d := versionedDomain{domain{}, p.Validator}
		if err = r.Execute(ctx, provider, d, func() Sample {
			if calls > 0 {
				return Sample{}
			}
			return sample()
		}); !errors.Is(err, ErrPaused) {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		<-time.After(p.Retry.MaxElapsed)
		db = database(t, path)
		r, err = db.Resume(ctx, p.World, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Execute(ctx, provider, d, sample); !errors.Is(err, ErrBlocked) || calls != 1 || r.Status()["a"].Reason != "expired" {
			t.Fatal(err, calls, r.Status())
		}
		p.Retry.MaxElapsed *= 2
		if _, err = db.Create(ctx, p); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	})
}

func TestRetryPolicyValidation(t *testing.T) {
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	for _, edit := range []func(*Plan){
		func(p *Plan) { p.Version = 3 },
		func(p *Plan) { p.Retry.Initial = 0 },
		func(p *Plan) { p.Retry.MaxDelay = time.Millisecond },
		func(p *Plan) { p.Retry.MaxElapsed = -1 },
	} {
		p := retryPlan()
		edit(&p)
		if _, err := db.Create(t.Context(), p); err == nil {
			t.Fatal("invalid retry policy")
		}
	}
}

func TestLatePermanentFailureCannotBlockChild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "state.db")
		p := retryPlan()
		p.Tasks = append(p.Tasks, Task{ID: "b", Scope: "b", Actor: "actor", Attempts: 1, Depends: []string{"a"}})
		p.Timeout = time.Second
		r, err := database(t, path).Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		other := database(t, path)
		d := versionedDomain{domain{}, p.Validator}
		provider := fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil })
		err = r.Execute(ctx, fake(func(c context.Context, _ Envelope) (string, error) {
			<-c.Done()
			<-time.After(2 * time.Second)
			b, err := other.Resume(ctx, p.World, p.ID)
			if err != nil {
				t.Error(err)
				return "", ErrDenied
			}
			err = b.Execute(ctx, provider, d, func() Sample {
				if b.Status()["a"].State == "committed" {
					return Sample{}
				}
				return sample()
			})
			if !errors.Is(err, ErrPaused) {
				t.Error(err)
			}
			return "", ErrDenied
		}), d, sample)
		if !errors.Is(err, ErrPaused) {
			t.Fatal(err)
		}
		if err = r.Execute(ctx, provider, d, sample); err != nil || r.Status()["b"].State != "committed" {
			t.Fatal(err, r.Status())
		}
	})
}

func TestStaleReleaseDrainsIndependentResult(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "state.db")
			p := retryPlan()
			p.Timeout = 4 * time.Second
			p.Tasks = append(p.Tasks, Task{ID: "warm", Scope: "warm", Actor: "actor", Attempts: 1}, Task{ID: "b", Scope: "b", Actor: "actor", Attempts: 1})
			r, err := database(t, path).Create(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			r.admit(Observation{Sample: sample()}, 0, false)
			other := database(t, path)
			d := versionedDomain{domain{}, p.Validator}
			err = r.Execute(ctx, fake(func(c context.Context, e Envelope) (string, error) {
				switch e.Task {
				case "warm", "b":
					<-time.After(3 * time.Second)
					return e.Task, nil
				default:
					<-c.Done()
					<-time.After(time.Second)
					b, err := other.Resume(ctx, p.World, p.ID)
					if err != nil {
						t.Error(err)
						return "", ErrDenied
					}
					err = b.Execute(ctx, fake(func(_ context.Context, e Envelope) (string, error) {
						if blocked {
							return "", ErrDenied
						}
						return e.Task, nil
					}), d, sample)
					if !errors.Is(err, ErrPaused) {
						t.Error(err)
					}
					return "", ErrDenied
				}
			}), d, sample)
			if !errors.Is(err, ErrPaused) {
				t.Fatal(err)
			}
			resumed, err := other.Resume(ctx, p.World, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if s := resumed.Status()["b"]; s.State != "committed" || s.Attempts != 1 {
				t.Fatal(s)
			}
		})
	}
}
