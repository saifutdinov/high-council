package council

import "time"

// IOCounters records cumulative wall time with at least one task stalled
// on I/O. Count overlapping waits once. A zero At means unknown.
type IOCounters struct {
	At          time.Time
	StallMicros uint64
}

// WithIO compares consecutive readings from one scope on a fresh observation.
// The host sets a threshold of 1..1000 parts per thousand and requires IO.
// Neither disk capacity nor device utilization establishes stall pressure.
func (o Observation) WithIO(before, after IOCounters, thresholdPerMille uint64) Observation {
	o.Available &^= IO
	if thresholdPerMille == 0 || thresholdPerMille > 1000 || before.At.IsZero() || after.At.IsZero() || after.StallMicros < before.StallMicros {
		return o
	}
	elapsed := after.At.Sub(before.At).Microseconds()
	stalled := after.StallMicros - before.StallMicros
	if elapsed <= 0 || stalled > uint64(elapsed) {
		return o
	}
	o.Available |= IO
	// Both products fit because a Duration stores nanoseconds.
	if stalled*1000 >= uint64(elapsed)*thresholdPerMille {
		o.PressureSignals |= IO
	}
	return o
}
