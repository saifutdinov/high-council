package council

import "slices"

// DiskBudget describes one storage constraint in bytes. Available is space
// usable by the process after filesystem restrictions. Peak[n-1] is the
// additional space needed at n workers, including temporary and control
// writes. Existing files are already charged against Available.
type DiskBudget struct {
	Total, Available, Reserve uint64
	Known                     bool
	Ceiling                   float64
	Peak                      []uint64
}

// WithDisk adds all storage constraints at once to a fresh observation.
// Combine writes sharing a volume before calling. Require Disk in the
// monitor. Capacity readings do not establish I/O health.
func (o Observation) WithDisk(disks ...DiskBudget) Observation {
	o.Available &^= Disk
	if len(disks) == 0 {
		return o
	}
	for _, d := range disks {
		if !d.Known || d.Total == 0 || d.Available > d.Total {
			return o
		}
	}
	o.Available |= Disk
	o.Resources = slices.Clip(o.Resources)
	for _, d := range disks {
		if d.Available == 0 || d.Reserve < d.Total && d.Available <= d.Reserve {
			o.PressureSignals |= Disk
		}
		o.Resources = append(o.Resources, Resource{
			Total: d.Total, Used: d.Total - d.Available, Reserve: d.Reserve,
			Ceiling: d.Ceiling, Peak: slices.Clone(d.Peak),
		})
	}
	return o
}
