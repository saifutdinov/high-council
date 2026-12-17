package council

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestIOWindow(t *testing.T) {
	start := time.Unix(100, 0)
	before := IOCounters{At: start, StallMicros: 10}
	for _, tc := range []struct {
		name            string
		elapsed         time.Duration
		count, limit    uint64
		known, pressure bool
	}{
		{"idle", time.Second, 10, 1, true, false},
		{"below", time.Second, 100009, 100, true, false},
		{"boundary", time.Second, 100010, 100, true, true},
		{"above", time.Second, 100011, 100, true, true},
		{"longer window", 2 * time.Second, 100010, 100, true, false},
		{"full", time.Second, 1000010, 1000, true, true},
		{"reset", time.Second, 9, 100, false, false},
		{"impossible", time.Second, math.MaxUint64, 100, false, false},
		{"same", 0, 10, 100, false, false},
		{"older", -time.Second, 10, 100, false, false},
		{"too short", time.Nanosecond, 10, 100, false, false},
		{"no threshold", time.Second, 10, 0, false, false},
		{"bad threshold", time.Second, 10, 1001, false, false},
	} {
		base := Observation{Sample: sample(), Available: Disk | IO, PressureSignals: Thermal}
		o := base.WithIO(before, IOCounters{At: start.Add(tc.elapsed), StallMicros: tc.count}, tc.limit)
		if (o.Available&IO != 0) != tc.known || (o.PressureSignals&IO != 0) != tc.pressure || o.Available&Disk == 0 || o.PressureSignals&Disk != 0 || o.PressureSignals&Thermal == 0 || !reflect.DeepEqual(o.Sample, sample()) {
			t.Fatal(tc.name, o)
		}
	}
}

func TestIODispatch(t *testing.T) {
	r := run(t, task("a"))
	s := sample()
	var a IOCounters
	b := IOCounters{At: time.Unix(100, 0)}
	m := Monitor{Required: Disk | IO, Observe: func() Observation { return (Observation{Sample: s, Available: Disk}).WithIO(a, b, 100) }}
	calls := 0
	p := fake(func(_ context.Context, e Envelope) (string, error) { calls++; return e.Task, nil })
	paused := func(reason string) {
		t.Helper()
		err := r.ExecuteMonitored(t.Context(), p, domain{}, m)
		if !errors.Is(err, ErrPaused) || r.Admission().Reason != reason || calls != 0 || r.Status()["a"].Attempts != 0 {
			t.Fatal(err, r.Admission())
		}
	}
	paused("missing_signal")
	a = b
	b.At = b.At.Add(time.Second)
	b.StallMicros = 100000
	s.Window++
	paused("pressure")
	if r.Admission().Pressure != IO {
		t.Fatal(r.Admission())
	}
	a = b
	b.At = b.At.Add(time.Second)
	paused("recovery")
	s.Window++
	s.Stable = false
	paused("recovery")
	s.Window++
	s.Stable = true
	if err := r.ExecuteMonitored(t.Context(), p, domain{}, m); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
}
