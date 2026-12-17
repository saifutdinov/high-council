package council

import (
	"math"
	"math/bits"
	"slices"
)

// HostCPU covers the logical CPUs accessible to inference after affinity
// and cpuset restrictions. Used bounds other work on that set in millicores.
// Native sources include engine work in this upper estimate.
// Known requires both the processor count and the load measurement.
type HostCPU struct {
	Logical, Used uint64
	Known         bool
}

// CgroupCPU describes one finite quota. Quota and Period use the same
// time unit. Used bounds non-engine work in this group in millicores.
// Known requires both the quota and the load measurement.
type CgroupCPU struct {
	Quota, Period, Used uint64
	Known               bool
}

// CPUProfile measures reserve and whole-engine peaks in millicores
// (1000 per logical CPU), including control and validation work.
type CPUProfile struct {
	Reserve uint64
	Ceiling float64
	Peak    []uint64
}

// WithCPU adds independent constraints to a fresh observation. Supply all
// finite ancestors, an empty slice for verified unrestricted operation,
// or nil if quota discovery failed. Require CPU in the monitor.
func (o Observation) WithCPU(host HostCPU, groups []CgroupCPU, profile CPUProfile) Observation {
	const scale = 1000
	o.Available &^= CPU
	if !host.Known || host.Logical == 0 || host.Logical > math.MaxUint64/scale || groups == nil {
		return o
	}
	resources := make([]Resource, 0, len(groups)+1)
	add := func(total, used uint64) {
		resources = append(resources, Resource{Total: total, Used: used, Reserve: profile.Reserve, Ceiling: profile.Ceiling, Peak: slices.Clone(profile.Peak)})
	}
	add(host.Logical*scale, host.Used)
	for _, g := range groups {
		// Keep the full product until division and round capacity down.
		hi, lo := bits.Mul64(g.Quota, scale)
		if !g.Known || hi >= g.Period { // Includes zero periods and quotient overflow.
			return o
		}
		total, _ := bits.Div64(hi, lo, g.Period)
		add(total, g.Used)
	}
	for _, r := range resources {
		if r.Used >= r.Total {
			o.PressureSignals |= CPU
		}
	}
	o.Available |= CPU
	o.Resources = append(slices.Clip(o.Resources), resources...)
	return o
}
