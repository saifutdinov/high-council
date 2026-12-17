package council

import (
	"context"
	"errors"
	"testing"
)

func TestThermalSignals(t *testing.T) {
	for _, tc := range []struct {
		states          []ThermalState
		known, pressure bool
	}{
		{nil, false, false},
		{[]ThermalState{ThermalNormal, ThermalNormal}, true, false},
		{[]ThermalState{ThermalNormal, ThermalUnknown}, false, false},
		{[]ThermalState{255}, false, false},
		{[]ThermalState{ThermalNormal, ThermalHot}, true, true},
		{[]ThermalState{ThermalUnknown, ThermalHot}, false, true},
		{[]ThermalState{ThermalHot, ThermalUnknown}, false, true},
	} {
		o := (Observation{Available: Thermal | CPU, PressureSignals: IO}).WithThermal(tc.states...)
		if (o.Available&Thermal != 0) != tc.known || (o.PressureSignals&Thermal != 0) != tc.pressure || o.Available&CPU == 0 || o.PressureSignals&IO == 0 {
			t.Fatal(tc, o)
		}
	}
}

func TestThermalDispatch(t *testing.T) {
	r := run(t, task("a"))
	s := sample()
	state := ThermalUnknown
	m := Monitor{Required: Thermal, Observe: func() Observation { return (Observation{Sample: s}).WithThermal(state) }}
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
	state = ThermalHot
	s.Window++
	paused("pressure")
	state = ThermalNormal
	paused("recovery")
	s.Window++
	s.Stable = false
	paused("recovery")
	s.Window++
	s.Stable = true
	if err := r.ExecuteMonitored(t.Context(), p, domain{}, m); err != nil || calls != 1 || r.Admission().Workers != 1 {
		t.Fatal(err, calls, r.Admission())
	}
}
