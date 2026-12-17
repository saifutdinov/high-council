package council

import (
	"context"
	"math"
)

// Resource describes one independent constraint. Peak[n-1] includes all
// engine costs at n workers, Used excludes those costs.
type Resource struct {
	Total, Used, Reserve uint64
	Peak                 []uint64
	Ceiling              float64
}

// Sample is supplied by a trusted monitor. Stable denotes a completed
// observation window after cooldown. Rates are validated objects per second.
type Sample struct {
	Window                       uint64
	Slots, Control, ContextBytes int
	Resources                    []Resource
	Rates                        []float64
	Stable, Pressure             bool
}

// Signals identifies measurements supplied by a trusted host monitor.
type Signals uint16

const (
	CPU Signals = 1 << iota
	Memory
	GPU
	VRAM
	Disk
	IO
	Swap
	Thermal
	Latency
	allSignals = CPU | Memory | GPU | VRAM | Disk | IO | Swap | Thermal | Latency
)

// Observation distinguishes an unavailable measurement from a healthy zero.
// Resources still carries the numerical constraints for worker admission.
type Observation struct {
	Sample
	Available, PressureSignals Signals
	ControlPending             bool
}

type Monitor struct {
	Required Signals
	Observe  func() Observation
}

// Admission is the last local resource decision. Workers is a ceiling, not
// a measurement of active requests or concurrent inference.
type Admission struct {
	Workers, Control  int
	Window            uint64
	Reason            string
	Missing, Pressure Signals
}

func (r *Run) Admission() Admission {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.admission
}

// ExecuteMonitored requires an explicit, nonempty set of critical signals.
// A pressure pause requires a fresh stable window on the same Run.
func (r *Run) ExecuteMonitored(ctx context.Context, p Provider, d Domain, m Monitor) error {
	return r.execute(ctx, p, d, m, true)
}

func (s Sample) limit(current int) (int, string) {
	switch {
	case s.Pressure:
		return 0, "pressure"
	case s.Slots <= 0:
		return 0, "slots"
	case s.Control < 0 || s.Control > s.Slots:
		return 0, "policy"
	case s.Control == s.Slots:
		return 0, "control"
	case s.ContextBytes <= 0:
		return 0, "context"
	case len(s.Resources) == 0:
		return 0, "telemetry"
	case len(s.Rates) == 0:
		return 0, "profile"
	}
	bound := min(current+1, s.Slots-s.Control, len(s.Rates))
	for i := 0; i < bound; i++ {
		rate := s.Rates[i]
		if !(rate > 0) || math.IsInf(rate, 0) {
			return i, "profile"
		}
		if i > 0 && (rate <= s.Rates[i-1] || i >= current && !s.Stable) {
			return i, ""
		}
		for _, res := range s.Resources {
			fraction := res.Ceiling
			if fraction == 0 {
				fraction = .9
			}
			if res.Total == 0 {
				return i, "telemetry"
			}
			if !(fraction > 0 && fraction <= 1) || res.Reserve == 0 || res.Reserve >= res.Total {
				return i, "policy"
			}
			if i >= len(res.Peak) || res.Peak[i] == 0 {
				return i, "profile"
			}
			cap := res.Total - res.Reserve
			if fraction < 1 {
				cap = min(cap, uint64(float64(res.Total)*fraction))
			}
			if res.Used >= cap || res.Peak[i] > cap-res.Used {
				return i, "resource"
			}
		}
	}
	return bound, ""
}

func (r *Run) admit(o Observation, required Signals, strict bool) {
	s := o.Sample
	if o.ControlPending && s.Control == 0 {
		s.Control = 1
	}
	a := Admission{Window: s.Window, Control: s.Control, Missing: required &^ o.Available, Pressure: o.PressureSignals}
	fresh := s.Stable && s.Window > r.window
	s.Stable = fresh
	switch {
	case strict && (required == 0 || (required|o.Available|o.PressureSignals)&^allSignals != 0):
		a.Reason = "policy"
	case s.Pressure || a.Pressure != 0:
		a.Reason = "pressure"
	case a.Missing != 0:
		a.Reason = "missing_signal"
	case strict && s.Window < r.lastWindow:
		a.Reason = "stale_window"
	default:
		a.Workers, a.Reason = s.limit(r.capacity)
	}
	if strict {
		if a.Workers == 0 && a.Reason != "control" {
			r.recovering = true
			r.window = max(r.window, s.Window, r.lastWindow)
		}
		if a.Workers > 0 && r.recovering {
			if !fresh {
				a.Workers, a.Reason = 0, "recovery"
			} else {
				a.Workers = 1
				r.recovering = false
				r.window = s.Window
			}
		}
		r.lastWindow = max(r.lastWindow, s.Window)
	}
	if (strict || a.Workers > 1) && a.Workers > r.capacity || a.Workers < r.capacity {
		r.window = max(r.window, s.Window)
	}
	if a.Workers > 0 {
		a.Reason = ""
	}
	r.capacity = a.Workers
	r.mu.Lock()
	r.admission = a
	r.mu.Unlock()
}
