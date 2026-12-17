package council

import "slices"

// HostMemory is a single physical pool in bytes. Engine is the measured
// portion already charged to this pool and also included in the peak profile.
// Known distinguishes an unavailable sample from zero available bytes.
type HostMemory struct {
	Total, Available, Engine uint64
	Known                    bool
}

// CgroupMemory describes one finite constraint on the inference process.
// Engine must be part of Current. Supply every applicable finite ancestor.
type CgroupMemory struct {
	Limit, Current, Engine uint64
	Known                  bool
}

// MemoryProfile uses the same units and worker levels as Resource.
// Peak includes the entire engine, including control capacity.
type MemoryProfile struct {
	Reserve uint64
	Ceiling float64
	Peak    []uint64
}

// WithDarwinMemory adds memory to a fresh observation. On a unified device
// one combined peak covers CPU and GPU allocations. VRAM then denotes the
// shared capacity check, not a separate measurement of GPU usage.
func (o Observation) WithDarwinMemory(host HostMemory, unified bool, profile MemoryProfile) Observation {
	signals := Memory
	if unified {
		signals |= VRAM
	}
	return o.withMemory(host, []CgroupMemory{}, profile, signals)
}

// WithLinuxMemory adds the host and all finite cgroup limits independently.
// A nil list means unknown quotas. A checked, unbounded hierarchy is an empty
// non-nil list. The profile must cover allocations charged to each limit.
func (o Observation) WithLinuxMemory(host HostMemory, groups []CgroupMemory, profile MemoryProfile) Observation {
	return o.withMemory(host, groups, profile, Memory)
}

func (o Observation) withMemory(host HostMemory, groups []CgroupMemory, profile MemoryProfile, signals Signals) Observation {
	o.Available &^= signals
	if !host.Known || host.Total == 0 || host.Available > host.Total || host.Engine > host.Total-host.Available || groups == nil {
		return o
	}
	for _, g := range groups {
		if !g.Known || g.Engine > g.Current {
			return o
		}
	}
	o.Available |= signals
	o.Resources = slices.Clip(o.Resources)
	add := func(total, current, engine uint64) {
		if current >= total {
			o.PressureSignals |= Memory
		}
		peaks := slices.Clone(profile.Peak)
		for i, peak := range peaks {
			// A lower projected worker count cannot reclaim resident bytes instantly.
			// A missing peak remains unknown, even when residency is known.
			if peak > 0 {
				peaks[i] = max(peak, engine)
			}
		}
		o.Resources = append(o.Resources, Resource{Total: total, Used: current - engine, Peak: peaks, Reserve: profile.Reserve, Ceiling: profile.Ceiling})
	}
	add(host.Total, host.Total-host.Available, host.Engine)
	for _, g := range groups {
		add(g.Limit, g.Current, g.Engine)
	}
	return o
}
