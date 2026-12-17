package council

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestDarwinCPUWindow(t *testing.T) {
	first := "CPU usage: 90% user, 10% sys, 0% idle\n"
	second := "CPU usage: 12.50% user, 0.01% sys, 87.49% idle \n"
	h, err := parseDarwinCPU("8\n", first+"other\n"+second)
	if err != nil || !h.Known || h.Logical != 8 || h.Used != 1001 {
		t.Fatal(h, err)
	}
	for _, raw := range []string{first, first + second + second, first + strings.Replace(second, "12.50", "NaN", 1), first + strings.Replace(second, "87.49", "-1", 1), first + strings.Replace(second, "87.49", "10", 1)} {
		if h, err := parseDarwinCPU("8", raw); err == nil || h.Known {
			t.Fatal(h, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if h, err := ReadDarwinCPU(ctx); !errors.Is(err, context.Canceled) || h.Known {
		t.Fatal(h, err)
	}
	if h, q, err := ReadLinuxCPU(ctx, 1); !errors.Is(err, context.Canceled) || h.Known || q != nil {
		t.Fatal(h, q, err)
	}
}

func TestDarwinCPUNative(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("HC_TEST_DARWIN_CPU") != "1" {
		t.Skip("opt-in Darwin source check")
	}
	h, err := ReadDarwinCPU(t.Context())
	if err != nil || !h.Known || h.Logical == 0 || h.Used > 1000*h.Logical {
		t.Fatal(h, err)
	}
	t.Log(h)
}

func cpuFiles() (fstest.MapFS, fstest.MapFS, fstest.MapFS) {
	p, proc, g := memoryFiles()
	proc["status"] = fixtureFile("Cpus_allowed:\t00000005\n")
	p["stat"] = fixtureFile("cpu0 10 0 0 10 0 0 0 0 5 0\ncpu1 10 0 0 0 0 0 0 0\ncpu2 20 0 0 0 0 0 0 0\n")
	g["cgroup.controllers"] = fixtureFile("cpu io")
	g["tenant/jobs/model/cpu.max"] = fixtureFile("50000 100000\n")
	g["tenant/jobs/model/cpu.stat"] = fixtureFile("usage_usec 10\n")
	g["tenant/jobs/cpu.max"] = fixtureFile("max 100000\n")
	g["tenant/cpu.max"] = fixtureFile("150000 100000\n")
	g["tenant/cpu.stat"] = fixtureFile("usage_usec 100\n")
	proc["task/7/status"] = proc["status"]
	proc["task/7/cgroup"] = proc["cgroup"]
	return p, proc, g
}

func advanceCPU(p, g fstest.MapFS) {
	p["stat"] = fixtureFile("cpu0 35 0 0 85 0 0 0 0 25 0\ncpu1 110 0 0 0 0 0 0 0\ncpu2 20 0 0 100 0 0 0 0\n")
	g["tenant/jobs/model/cpu.stat"] = fixtureFile("usage_usec 100011\n")
	g["tenant/cpu.stat"] = fixtureFile("usage_usec 750100\n")
}

func TestLinuxCPUWindow(t *testing.T) {
	p, proc, g := cpuFiles()
	h, q, err := readLinuxCPU(p, proc, g, func() (time.Duration, error) { advanceCPU(p, g); return time.Second, nil })
	if err != nil || h != (HostCPU{Known: true, Logical: 2, Used: 250}) || len(q) != 2 || q[0] != (CgroupCPU{Known: true, Quota: 50000, Period: 100000, Used: 101}) || q[1].Used != 750 {
		t.Fatal(h, q, err)
	}
	o := (Observation{Sample: sample()}).WithCPU(h, q, CPUProfile{Reserve: 10, Peak: []uint64{350}})
	if n, reason := o.limit(0); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
}

func TestLinuxCPURejectsUnstableWindow(t *testing.T) {
	for _, key := range []string{"quota", "missing", "counter", "mask", "membership", "ticks", "period", "controller", "cancel", "elapsed", "usage overflow", "unlimited"} {
		t.Run(key, func(t *testing.T) {
			p, proc, g := cpuFiles()
			h, q, err := readLinuxCPU(p, proc, g, func() (time.Duration, error) {
				advanceCPU(p, g)
				switch key {
				case "quota":
					g["tenant/cpu.max"] = fixtureFile("140000 100000")
				case "missing":
					delete(g, "tenant/cpu.stat")
				case "counter":
					g["tenant/cpu.stat"] = fixtureFile("usage_usec 99")
				case "mask":
					proc["status"] = fixtureFile("Cpus_allowed: 00000003")
					proc["task/7/status"] = proc["status"]
				case "membership":
					proc["cgroup"] = fixtureFile("0::/")
					proc["task/7/cgroup"] = proc["cgroup"]
				case "ticks":
					p["stat"] = fixtureFile("cpu0 0 0 0 99 0 0 0 0\ncpu2 20 0 0 100 0 0 0 0\n")
				case "period":
					g["tenant/cpu.max"] = fixtureFile("150000 0")
				case "controller":
					g["cgroup.controllers"] = fixtureFile("memory")
				case "cancel":
					return 0, context.Canceled
				case "elapsed":
					return 0, nil
				case "usage overflow":
					g["tenant/cpu.stat"] = fixtureFile("usage_usec 18446744073709551615")
				case "unlimited":
					g["tenant/jobs/cpu.max"] = fixtureFile("max 200000")
				}
				return time.Second, nil
			})
			if err == nil || h.Known || q != nil || strings.Contains(err.Error(), "tenant") {
				t.Fatal(h, q, err)
			}
		})
	}
}

func TestLinuxCPUUnrestricted(t *testing.T) {
	p, proc, g := cpuFiles()
	proc["cgroup"] = fixtureFile("0::/\n")
	proc["status"] = fixtureFile("Cpus_allowed:\t00000001,00000001\n")
	proc["task/7/status"] = proc["status"]
	proc["task/7/cgroup"] = proc["cgroup"]
	p["stat"] = fixtureFile("cpu0 0 0 0 0 0 0 0 0\ncpu32 0 0 0 0 0 0 0 0\n")
	h, q, err := readLinuxCPU(p, proc, g, func() (time.Duration, error) {
		p["stat"] = fixtureFile("cpu0 0 0 0 100 0 0 0 0\ncpu32 1 0 0 2 0 0 0 0\n")
		return time.Second, nil
	})
	if err != nil || !h.Known || h.Logical != 2 || h.Used != 334 || q == nil || len(q) != 0 {
		t.Fatal(h, q, err)
	}
}

func TestUnavailableCPUStopsBeforeWindow(t *testing.T) {
	for _, key := range []string{"root", "missing CPU", "bad mask", "missing quota", "permission"} {
		t.Run(key, func(t *testing.T) {
			p, proc, g := cpuFiles()
			switch key {
			case "root":
				g["cpu.max"] = fixtureFile("max 100000")
			case "missing CPU":
				proc["status"] = fixtureFile("Cpus_allowed: 8")
			case "bad mask":
				proc["status"] = fixtureFile("Cpus_allowed: 1,0")
			case "missing quota":
				delete(g, "tenant/jobs/cpu.max")
			}
			proc["task/7/status"] = proc["status"]
			denied := ""
			if key == "permission" {
				denied = "tenant/cpu.stat"
			}
			h, q, err := readLinuxCPU(p, proc, deniedMemoryFile{g, denied}, func() (time.Duration, error) { t.Fatal("unexpected wait"); return 0, nil })
			if err == nil || h.Known || q != nil || strings.Contains(err.Error(), "tenant") {
				t.Fatal(h, q, err)
			}
			r := run(t, task("a"))
			err = r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: CPU, Observe: func() Observation { return (Observation{Sample: sample()}).WithCPU(h, q, CPUProfile{}) }})
			if !errors.Is(err, ErrPaused) || r.Admission().Reason != "missing_signal" || r.Status()["a"].Attempts != 0 {
				t.Fatal(err, r.Admission())
			}
		})
	}
}

func TestLinuxCPUThreadPlacement(t *testing.T) {
	for _, key := range []string{"same", "affinity", "group", "missing", "gone"} {
		t.Run(key, func(t *testing.T) {
			p, proc, g := cpuFiles()
			proc["task/8/status"] = proc["status"]
			proc["task/8/cgroup"] = proc["cgroup"]
			h, q, err := readLinuxCPU(p, proc, g, func() (time.Duration, error) {
				advanceCPU(p, g)
				switch key {
				case "affinity":
					proc["task/8/status"] = fixtureFile("Cpus_allowed: 00000001")
				case "group":
					proc["task/8/cgroup"] = fixtureFile("0::/tenant/other")
				case "missing":
					delete(proc, "task/8/status")
				case "gone":
					delete(proc, "task/8/status")
					delete(proc, "task/8/cgroup")
				}
				return time.Second, nil
			})
			if key == "same" {
				if err != nil || !h.Known || len(q) != 2 {
					t.Fatal(h, q, err)
				}
			} else if err == nil || h.Known || q != nil {
				t.Fatal(h, q, err)
			}
		})
	}
}
