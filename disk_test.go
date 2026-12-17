package council

import (
	"errors"
	"testing"
)

func TestDiskBudget(t *testing.T) {
	base := Observation{Sample: sample(), Available: Memory}
	d := DiskBudget{Known: true, Total: 1000, Available: 300, Reserve: 200, Peak: []uint64{100, 101}}
	o := base.WithDisk(d)
	d.Peak[0] = 101
	if n, _ := o.limit(1); n != 1 || o.Available != Memory|Disk || o.PressureSignals != 0 || len(base.Resources) != 1 {
		t.Fatal(n, o)
	}
	if n, reason := base.WithDisk(d).limit(0); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
	d.Reserve = 10
	d.Available = 200
	if n, reason := base.WithDisk(d).limit(0); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
	d.Ceiling = 1
	if n, _ := base.WithDisk(d).limit(1); n != 2 {
		t.Fatal(n)
	}
	base.PressureSignals = IO
	if o := base.WithDisk(d); o.PressureSignals != IO || o.Available&IO != 0 {
		t.Fatal(o)
	}
}

func TestDiskPausesBeforeDispatch(t *testing.T) {
	good := DiskBudget{Known: true, Total: 1000, Available: 500, Reserve: 100, Peak: []uint64{50}}
	for _, tc := range []struct {
		name, reason string
		edit         func(*DiskBudget)
	}{
		{"missing", "missing_signal", func(d *DiskBudget) { d.Known = false }},
		{"invalid", "missing_signal", func(d *DiskBudget) { d.Available = 1001 }},
		{"zero total", "missing_signal", func(d *DiskBudget) { d.Total = 0; d.Available = 0 }},
		{"full", "pressure", func(d *DiskBudget) { d.Available = 0 }},
		{"reserve", "pressure", func(d *DiskBudget) { d.Available = d.Reserve }},
		{"second volume", "resource", func(d *DiskBudget) { d.Available = 149 }},
		{"no reserve", "policy", func(d *DiskBudget) { d.Reserve = 0 }},
		{"no peak", "profile", func(d *DiskBudget) { d.Peak = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := good
			tc.edit(&d)
			base := Observation{Sample: sample(), Available: Disk | CPU}
			o := base.WithDisk(good, d)
			if tc.reason == "missing_signal" && (o.Available != CPU || len(o.Resources) != 1) {
				t.Fatal(o)
			}
			r := run(t, task("a"))
			err := r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: Disk, Observe: func() Observation { return o }})
			if !errors.Is(err, ErrPaused) || r.Admission().Reason != tc.reason || r.Status()["a"].Attempts != 0 || o.PressureSignals&IO != 0 {
				t.Fatal(err, r.Admission())
			}
		})
	}
	if o := (Observation{Available: Disk}).WithDisk(); o.Available != 0 {
		t.Fatal(o)
	}
}
