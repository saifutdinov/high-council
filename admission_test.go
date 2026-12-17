package council

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
)

func TestRequiredSignalsBeforeLease(t *testing.T) {
	ctx := t.Context()
	db := database(t, filepath.Join(t.TempDir(), "state.db"))
	p := retryPlan()
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	o := Observation{Sample: sample(), Available: CPU | Memory}
	m := Monitor{Required: CPU | Memory | Thermal, Observe: func() Observation { return o }}
	calls := 0
	provider := fake(func(_ context.Context, e Envelope) (string, error) { calls++; return e.Task, nil })
	d := versionedDomain{domain{}, p.Validator}
	if err = r.ExecuteMonitored(ctx, provider, d, m); !errors.Is(err, ErrPaused) {
		t.Fatal(err)
	}
	if a := r.Admission(); a.Reason != "missing_signal" || a.Missing != Thermal || a.Workers != 0 || calls != 0 {
		t.Fatal(a, calls)
	}
	resumed, err := db.Resume(ctx, p.World, p.ID)
	if err != nil || resumed.Status()["a"].Attempts != 0 {
		t.Fatal(err)
	}
	o.Available |= Thermal
	o.Window++
	if err = r.ExecuteMonitored(ctx, provider, d, m); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestPressureRecoveryWindow(t *testing.T) {
	r := run(t, task("a"), task("b", "a"))
	ctx := t.Context()
	o := Observation{Sample: sample(), Available: CPU | Memory | Thermal}
	m := Monitor{Required: Memory | Thermal, Observe: func() Observation { return o }}
	calls := 0
	provider := fake(func(_ context.Context, e Envelope) (string, error) {
		calls++
		if e.Task == "a" {
			o.PressureSignals = Thermal
			o.Window = 5
		}
		return e.Task, nil
	})
	check := func(reason string) {
		t.Helper()
		err := r.ExecuteMonitored(ctx, provider, domain{}, m)
		a := r.Admission()
		if !errors.Is(err, ErrPaused) || a.Workers != 0 || a.Reason != reason || calls != 1 || r.Status()["b"].Attempts != 0 {
			t.Fatal(err, a, calls)
		}
	}
	check("pressure")
	if r.Admission().Pressure != Thermal {
		t.Fatal(r.Admission())
	}
	o.PressureSignals = 0
	check("recovery")
	o.Stable = false
	o.Window++
	check("recovery")
	o.Window++
	o.Stable = true
	if err := r.ExecuteMonitored(ctx, provider, domain{}, m); err != nil || calls != 2 || r.Admission().Workers != 1 {
		t.Fatal(err, calls, r.Admission())
	}
}

func TestControlPriority(t *testing.T) {
	r := run(t, task("a"), task("b", "a"))
	o := Observation{Sample: sample(), Available: CPU}
	o.Slots = 1
	o.Control = 0
	m := Monitor{Required: CPU, Observe: func() Observation { return o }}
	ctx := t.Context()
	provider := fake(func(_ context.Context, e Envelope) (string, error) {
		o.ControlPending = e.Task == "a"
		return e.Task, nil
	})
	if err := r.ExecuteMonitored(ctx, provider, domain{}, m); !errors.Is(err, ErrPaused) || r.Admission().Reason != "control" || r.Status()["b"].Attempts != 0 {
		t.Fatal(err, r.Admission())
	}
	o.ControlPending = false
	if err := r.ExecuteMonitored(ctx, provider, domain{}, m); err != nil {
		t.Fatal(err)
	}
}

func TestAdmissionReasons(t *testing.T) {
	for _, tc := range []struct {
		reason string
		edit   func(*Sample)
	}{
		{"pressure", func(s *Sample) { s.Pressure = true }},
		{"control", func(s *Sample) { s.Control = s.Slots }},
		{"slots", func(s *Sample) { s.Slots = 0 }},
		{"context", func(s *Sample) { s.ContextBytes = 0 }},
		{"telemetry", func(s *Sample) { s.Resources = nil }},
		{"profile", func(s *Sample) { s.Rates = nil }},
		{"profile", func(s *Sample) { s.Resources[0].Peak = nil }},
		{"resource", func(s *Sample) { s.Resources[0].Used = 80 }},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			r := run(t, task("a"))
			s := sample()
			tc.edit(&s)
			if err := r.Execute(t.Context(), nil, nil, func() Sample { return s }); !errors.Is(err, ErrPaused) || r.Admission().Reason != tc.reason {
				t.Fatal(err, r.Admission())
			}
		})
	}
}

func TestControlReserveAndGrowth(t *testing.T) {
	r := run(t, task("a"), task("b", "a"), task("c", "b"))
	o := Observation{Sample: sample(), Available: Memory}
	o.Rates = []float64{1, 2, 3}
	o.Resources[0].Peak = []uint64{10, 20, 30}
	m := Monitor{Required: Memory, Observe: func() Observation { o.Window++; return o }}
	err := r.ExecuteMonitored(t.Context(), fake(func(_ context.Context, e Envelope) (string, error) {
		a := r.Admission()
		if a.Workers > 2 || a.Control != 1 {
			t.Error(a)
		}
		return e.Task, nil
	}), domain{}, m)
	if err != nil || r.Admission().Workers != 2 {
		t.Fatal(err, r.Admission())
	}
}

func TestMonitorRejectsBadPolicy(t *testing.T) {
	for _, tc := range []struct {
		required Signals
		control  int
	}{{0, 1}, {Signals(1 << 15), 1}, {CPU, -1}} {
		r := run(t, task("a"))
		o := Observation{Sample: sample(), Available: CPU, ControlPending: true}
		o.Control = tc.control
		err := r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: tc.required, Observe: func() Observation { return o }})
		if !errors.Is(err, ErrPaused) || r.Admission().Reason != "policy" {
			t.Fatal(err, r.Admission())
		}
	}
}

func TestRecoveryRejectsOlderWindow(t *testing.T) {
	r := run(t, task("a"))
	o := Observation{Sample: sample(), Available: CPU, PressureSignals: CPU}
	m := Monitor{Required: CPU, Observe: func() Observation { return o }}
	for _, step := range []struct {
		window   uint64
		stable   bool
		pressure Signals
	}{{5, true, CPU}, {10, false, 0}, {9, true, 0}} {
		o.Window, o.Stable, o.PressureSignals = step.window, step.stable, step.pressure
		if err := r.ExecuteMonitored(t.Context(), nil, nil, m); !errors.Is(err, ErrPaused) {
			t.Fatal(step, err, r.Admission())
		}
	}
}

func TestPressureDrainsActiveWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run(t, task("a"), task("b"), task("c"), task("d"))
		started := make(chan string, 4)
		release := make(chan struct{})
		done := make(chan error, 1)
		m := Monitor{Required: CPU, Observe: func() Observation {
			o := Observation{Sample: sample(), Available: CPU}
			if r.Status()["a"].State == "committed" {
				o.Window = 2
			}
			if r.Status()["b"].State == "committed" {
				o.PressureSignals = CPU
			}
			return o
		}}
		p := fake(func(_ context.Context, e Envelope) (string, error) {
			started <- e.Task
			if e.Task == "c" {
				<-release
			}
			return e.Task, nil
		})
		go func() { done <- r.ExecuteMonitored(t.Context(), p, domain{}, m) }()
		synctest.Wait()
		if len(started) != 3 || r.Admission().Reason != "pressure" || r.Status()["c"].State != "running" {
			t.Fatal(len(started), r.Admission(), r.Status())
		}
		close(release)
		if err := <-done; !errors.Is(err, ErrPaused) || r.Status()["c"].State != "committed" || r.Status()["d"].Attempts != 0 {
			t.Fatal(err, r.Status())
		}
	})
}

func TestLegacyNilObserverKeepsWindow(t *testing.T) {
	r := run(t, task("a"))
	r.admit(Observation{Sample: sample()}, 0, false)
	r.admit(Observation{Sample: sample()}, 0, false)
	before := r.Admission()
	if before.Workers != 2 {
		t.Fatal(before)
	}
	if err := r.Execute(t.Context(), nil, nil, nil); !errors.Is(err, ErrPaused) || r.Admission() != before {
		t.Fatal(err, r.Admission())
	}
	if err := r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: CPU}); !errors.Is(err, ErrPaused) || r.Admission().Missing != CPU {
		t.Fatal(err, r.Admission())
	}
}
