package council

import (
	"context"
	"errors"
	"math"
	"testing"
)

func memoryBase() Observation {
	o := Observation{Sample: sample(), Available: CPU}
	o.Resources = nil
	return o
}

func memoryProfile() MemoryProfile {
	return MemoryProfile{Reserve: 10, Peak: []uint64{25, 40}}
}

func TestUnifiedMemory(t *testing.T) {
	base := memoryBase()
	host := HostMemory{Known: true, Total: 100, Available: 30, Engine: 20}
	profile := memoryProfile()
	o := base.WithDarwinMemory(host, true, profile)
	if o.Available != CPU|Memory|VRAM || len(o.Resources) != 1 || o.Resources[0].Used != 50 {
		t.Fatal(o)
	}
	if n, _ := o.limit(1); n != 2 {
		t.Fatal(n)
	}
	if len(base.Resources) != 0 || base.Available != CPU {
		t.Fatal("modified original")
	}
	profile.Peak[0] = 100
	if n, _ := o.limit(0); n != 1 {
		t.Fatal("shared mutable profile", n)
	}
	separate := base.WithDarwinMemory(host, false, memoryProfile())
	if separate.Available&VRAM != 0 {
		t.Fatal("fabricated discrete VRAM")
	}
}

func TestLinuxMemoryConstraints(t *testing.T) {
	host := HostMemory{Known: true, Total: 200, Available: 150, Engine: 10}
	limits := []CgroupMemory{
		{Known: true, Limit: 100, Current: 50, Engine: 10},
		{Known: true, Limit: 150, Current: 115, Engine: 10},
	}
	o := memoryBase().WithLinuxMemory(host, limits, memoryProfile())
	if len(o.Resources) != 3 || o.Resources[1].Used != 40 || o.Resources[2].Used != 105 {
		t.Fatal(o)
	}
	if n, _ := o.limit(1); n != 1 {
		t.Fatal("parent must constrain growth", n)
	}
	host.Available = 30
	o = memoryBase().WithLinuxMemory(host, limits, memoryProfile())
	if n, reason := o.limit(1); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
	host.Available = 150
	o = memoryBase().WithLinuxMemory(host, []CgroupMemory{}, memoryProfile())
	if n, _ := o.limit(1); n != 2 {
		t.Fatal("confirmed no finite quotas", n)
	}
}

func TestUnknownMemoryFailsClosed(t *testing.T) {
	base := Observation{Sample: sample(), Available: CPU | Memory | VRAM}
	host := HostMemory{Known: true, Total: 100, Available: 60}
	profile := memoryProfile()
	for _, o := range []Observation{
		base.WithDarwinMemory(HostMemory{}, true, profile),
		base.WithDarwinMemory(HostMemory{Known: true, Total: 100, Available: 101}, true, profile),
		base.WithDarwinMemory(HostMemory{Known: true, Total: 100, Available: 90, Engine: 11}, true, profile),
		base.WithLinuxMemory(host, nil, profile),
		base.WithLinuxMemory(host, []CgroupMemory{{Known: true, Limit: 100}, {}}, profile),
		base.WithLinuxMemory(host, []CgroupMemory{{Known: true, Current: 1, Engine: 2}}, profile),
	} {
		r := run(t, task("a"))
		err := r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: Memory, Observe: func() Observation { return o }})
		if !errors.Is(err, ErrPaused) || r.Admission().Missing != Memory || r.Admission().Reason != "missing_signal" || len(o.Resources) != 1 || o.Available&CPU == 0 {
			t.Fatal(err, r.Admission(), o)
		}
	}
}

func TestExhaustedMemoryAndRecovery(t *testing.T) {
	r := run(t, task("a"))
	host := HostMemory{Known: true, Total: 100, Available: 80}
	group := CgroupMemory{Known: true, Limit: 50, Current: math.MaxUint64}
	base := memoryBase()
	m := Monitor{Required: CPU | Memory, Observe: func() Observation { return base.WithLinuxMemory(host, []CgroupMemory{group}, memoryProfile()) }}
	for _, current := range []uint64{math.MaxUint64, 50, 45} {
		group.Current = current
		err := r.ExecuteMonitored(t.Context(), nil, nil, m)
		if !errors.Is(err, ErrPaused) || r.Status()["a"].Attempts != 0 || r.Admission().Missing != 0 {
			t.Fatal(err, r.Admission())
		}
	}
	base.Window++
	group.Current = 0
	if err := r.ExecuteMonitored(t.Context(), fake(func(context.Context, Envelope) (string, error) { return "ok", nil }), domain{}, m); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryResidencyAndUnknownPeak(t *testing.T) {
	base := memoryBase()
	host := HostMemory{Known: true, Total: 100, Available: 5, Engine: 60}
	profile := memoryProfile()
	o := base.WithDarwinMemory(host, true, profile)
	if n, reason := o.limit(1); n != 0 || reason != "resource" || o.Resources[0].Peak[0] != 60 || profile.Peak[0] != 25 {
		t.Fatal(n, reason, o)
	}
	profile.Peak[0] = 0
	o = base.WithDarwinMemory(host, true, profile)
	if n, reason := o.limit(0); n != 0 || reason != "profile" {
		t.Fatal(n, reason, o)
	}
}

func TestKnownZeroMemory(t *testing.T) {
	host := HostMemory{Known: true, Total: 100, Available: 0}
	for _, o := range []Observation{
		memoryBase().WithDarwinMemory(host, true, memoryProfile()),
		memoryBase().WithLinuxMemory(HostMemory{Known: true, Total: 100, Available: 80}, []CgroupMemory{{Known: true, Limit: 0}}, memoryProfile()),
	} {
		r := run(t, task("a"))
		err := r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: Memory, Observe: func() Observation { return o }})
		if !errors.Is(err, ErrPaused) || r.Admission().Missing != 0 || r.Admission().Pressure != Memory || r.Admission().Reason != "pressure" {
			t.Fatal(err, r.Admission())
		}
	}
}

func TestSharedPoolUnavailableClearsBothSignals(t *testing.T) {
	base := Observation{Sample: sample(), Available: CPU | Memory | VRAM}
	o := base.WithDarwinMemory(HostMemory{}, true, memoryProfile())
	if o.Available != CPU {
		t.Fatal(o.Available)
	}
	o = base.WithDarwinMemory(HostMemory{}, false, memoryProfile())
	if o.Available != CPU|VRAM {
		t.Fatal(o.Available)
	}
}

func TestIndependentMemoryObservations(t *testing.T) {
	base := memoryBase()
	base.Resources = make([]Resource, 0, 2)
	a := base.WithDarwinMemory(HostMemory{Known: true, Total: 100, Available: 70}, true, memoryProfile())
	b := base.WithDarwinMemory(HostMemory{Known: true, Total: 100, Available: 10}, true, memoryProfile())
	if a.Resources[0].Used != 30 || b.Resources[0].Used != 90 {
		t.Fatal(a, b)
	}
}
