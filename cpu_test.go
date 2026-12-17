package council

import (
	"errors"
	"math"
	"testing"
)

func TestCPUBudget(t *testing.T) {
	base := Observation{Sample: sample(), Available: Memory}
	profile := CPUProfile{Reserve: 50, Peak: []uint64{300, 600}}
	host := HostCPU{Logical: 2, Known: true}
	groups := []CgroupCPU{
		{Quota: 75000, Period: 100000, Used: 75, Known: true},
		{Quota: 150000, Period: 100000, Used: 1050, Known: true},
	}
	o := base.WithCPU(host, groups, profile)
	if o.Available != CPU|Memory || len(o.Resources) != 4 || o.Resources[2].Total != 750 || o.Resources[3].Total != 1500 {
		t.Fatal(o)
	}
	profile.Peak[0] = 1000
	if n, _ := o.limit(1); n != 1 {
		t.Fatal("busy parent must constrain growth", n)
	}
	profile.Peak[0] = 300
	if n, _ := base.WithCPU(host, groups[:1], profile).limit(1); n != 2 {
		t.Fatal("fractional quota boundary", n)
	}
	host.Logical = 1
	host.Used = 601
	if n, reason := base.WithCPU(host, []CgroupCPU{}, profile).limit(1); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
	if base.Available != Memory || len(base.Resources) != 1 {
		t.Fatal(base)
	}
}

func TestCPUQuotaFloor(t *testing.T) {
	for _, tc := range []struct{ quota, period, want uint64 }{
		{1, 3, 333}, {math.MaxUint64, math.MaxUint64, 1000}, {1, 1001, 0},
	} {
		o := Observation{}.WithCPU(HostCPU{Logical: 2, Known: true}, []CgroupCPU{{Known: true, Quota: tc.quota, Period: tc.period}}, CPUProfile{})
		if o.Available != CPU || len(o.Resources) != 2 || o.Resources[1].Total != tc.want || (o.PressureSignals == CPU) != (tc.want == 0) {
			t.Fatal(tc, o)
		}
	}
}

func TestUnknownCPUPausesDispatch(t *testing.T) {
	host := HostCPU{Logical: 2, Known: true}
	none := []CgroupCPU{}
	for _, tc := range []struct {
		host   HostCPU
		groups []CgroupCPU
	}{
		{HostCPU{Logical: 1}, none}, {HostCPU{Known: true}, none}, {HostCPU{Known: true, Logical: math.MaxUint64}, none},
		{host, nil}, {host, []CgroupCPU{{Quota: 1, Period: 1}}},
		{host, []CgroupCPU{{Known: true, Quota: 1}}},
		{host, []CgroupCPU{{Known: true, Quota: math.MaxUint64, Period: 1}}},
	} {
		o := (Observation{Sample: sample(), Available: CPU | Memory}).WithCPU(tc.host, tc.groups, CPUProfile{Reserve: 1, Peak: []uint64{1}})
		r := run(t, task("a"))
		err := r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: CPU, Observe: func() Observation { return o }})
		if o.Available != Memory || len(o.Resources) != 1 || !errors.Is(err, ErrPaused) || r.Admission().Reason != "missing_signal" || r.Status()["a"].Attempts != 0 {
			t.Fatal(tc, o, err, r.Admission())
		}
	}
}

func TestCPUReserveAndPressure(t *testing.T) {
	base := Observation{Sample: sample(), Available: Memory}
	profile := CPUProfile{Ceiling: 1, Reserve: 201, Peak: []uint64{300}}
	groups := []CgroupCPU{{Quota: 1, Period: 2, Known: true}}
	host := HostCPU{Logical: 2, Known: true}
	if n, reason := base.WithCPU(host, groups, profile).limit(0); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
	profile.Reserve = 200
	if n, _ := base.WithCPU(host, groups, profile).limit(0); n != 1 {
		t.Fatal(n)
	}
	base.PressureSignals = Thermal
	groups[0].Used = 500
	if o := base.WithCPU(host, groups, profile); o.PressureSignals != CPU|Thermal || o.Available != CPU|Memory {
		t.Fatal(o)
	}
}
