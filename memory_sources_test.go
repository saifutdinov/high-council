package council

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

const vmFixture = "Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 42.\nPages speculative: 40.\nPages inactive: 400.\n"

func TestDarwinSource(t *testing.T) {
	for _, tc := range []struct {
		total, stats string
		available    uint64
		ok           bool
	}{
		{"17179869184\n", vmFixture, 42 * 16384, true},
		{"100", strings.Replace(vmFixture, "42.", "0.", 1), 0, true},
		{"100", vmFixture, 0, false},
		{"17179869184", "Pages free: 1.", 0, false},
		{"17179869184", vmFixture + "Pages free: 1.\n", 0, false},
		{"17179869184", strings.Replace(vmFixture, "42.", "18446744073709551615.", 1), 0, false},
		{"17179869184", strings.Replace(vmFixture, "42.", "-1.", 1), 0, false},
		{"17179869184", strings.Replace(vmFixture, "16384", "0", 1), 0, false},
	} {
		h, err := parseDarwinMemory(tc.total, tc.stats)
		if (err == nil) != tc.ok || h.Known != tc.ok || h.Available != tc.available {
			t.Fatal(h, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if h, err := ReadDarwinMemory(ctx); !errors.Is(err, context.Canceled) || h.Known {
		t.Fatal(h, err)
	}
}

func TestDarwinNative(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("HC_TEST_DARWIN_MEMORY") != "1" {
		t.Skip("opt-in Darwin source check")
	}
	h, err := ReadDarwinMemory(t.Context())
	if err != nil || !h.Known || h.Total == 0 || h.Available > h.Total {
		t.Fatal(h, err)
	}
	t.Logf("physical=%d free=%d", h.Total, h.Available)
}

func fixtureFile(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
func memoryFiles() (fstest.MapFS, fstest.MapFS, fstest.MapFS) {
	return fstest.MapFS{
		"meminfo":        fixtureFile("MemTotal: 1024 kB\nMemFree: 1 kB\nMemAvailable: 100 kB\n"),
		"self/mountinfo": fixtureFile("42 1 0:27 / /sys/fs/cgroup rw - cgroup2 cgroup rw\n"),
	}, fstest.MapFS{"cgroup": fixtureFile("0::/tenant/jobs/model\n")}, fstest.MapFS{
		"cgroup.controllers":               fixtureFile("cpu memory io\n"),
		"tenant/jobs/model/memory.max":     fixtureFile("80000\n"),
		"tenant/jobs/model/memory.current": fixtureFile("1000\n"),
		"tenant/jobs/memory.max":           fixtureFile("max\n"),
		"tenant/memory.max":                fixtureFile("90000\n"),
		"tenant/memory.current":            fixtureFile("89000\n"),
	}
}

func TestLinuxSource(t *testing.T) {
	p, proc, g := memoryFiles()
	h, limits, err := readLinuxMemory(p, proc, g)
	if err != nil || !h.Known || h.Total != 1024*1024 || h.Available != 100*1024 || len(limits) != 2 || limits[0].Limit != 80000 || limits[1].Current != 89000 {
		t.Fatal(h, limits, err)
	}
	o := memoryBase().WithLinuxMemory(h, limits, memoryProfile())
	if n, reason := o.limit(0); n != 0 || reason != "resource" {
		t.Fatal(n, reason)
	}
	proc["cgroup"] = fixtureFile("0::/\n")
	p["meminfo"] = fixtureFile("MemTotal: 100 kB\nMemAvailable: 0 kB\n")
	h, limits, err = readLinuxMemory(p, proc, g)
	if err != nil || !h.Known || h.Available != 0 || limits == nil || len(limits) != 0 {
		t.Fatal(h, limits, err)
	}
	if h, q, err := ReadLinuxMemory(0); err == nil || h.Known || q != nil {
		t.Fatal(h, q, err)
	}
}

func TestLinuxSourcesFailClosed(t *testing.T) {
	for _, tc := range []struct{ file, content string }{
		{"meminfo", "MemTotal: 1024 kB\nMemFree: 31 kB\n"},
		{"meminfo", "MemTotal: 18446744073709551615 kB\nMemAvailable: 10 kB"},
		{"meminfo", "MemTotal: 10 kB\nMemAvailable: 11 kB"},
		{"meminfo", "MemTotal: 10 kB\nMemAvailable: 1 MB"},
		{"self/mountinfo", "42 1 0:27 /hidden /sys/fs/cgroup rw - cgroup2 cgroup rw"},
		{"cgroup", "2:memory:/tenant\n0::/\n"},
		{"cgroup", "0::/../private\n"},
		{"cgroup", "0::/tenant\n0::/\n"},
		{"cgroup.controllers", "cpu io"},
		{"memory.max", "max"},
		{"tenant/memory.current", ""},
		{"tenant/memory.max", "-1"},
		{"tenant/jobs/memory.max", "bogus"},
	} {
		p, proc, g := memoryFiles()
		switch tc.file {
		case "meminfo", "self/mountinfo":
			p[tc.file] = fixtureFile(tc.content)
		case "cgroup":
			proc[tc.file] = fixtureFile(tc.content)
		default:
			if tc.content == "" {
				delete(g, tc.file)
			} else {
				g[tc.file] = fixtureFile(tc.content)
			}
		}
		h, limits, err := readLinuxMemory(p, proc, g)
		if err == nil || h.Known || limits != nil || strings.Contains(err.Error(), "tenant") {
			t.Fatal(tc, h, limits, err)
		}
		o := memoryBase().WithLinuxMemory(h, limits, memoryProfile())
		if o.Available&Memory != 0 {
			t.Fatal(tc)
		}
	}
}

type movingProcess struct{ calls int }

func (m *movingProcess) Open(name string) (fs.File, error) {
	m.calls++
	path := "0::/tenant\n"
	if m.calls > 1 {
		path = "0::/\n"
	}
	return fstest.MapFS{"cgroup": fixtureFile(path)}.Open(name)
}

func TestMemoryProcessMoved(t *testing.T) {
	p, _, g := memoryFiles()
	if h, q, err := readLinuxMemory(p, &movingProcess{}, g); err == nil || h.Known || q != nil {
		t.Fatal(h, q, err)
	}
}

type deniedMemoryFile struct {
	fs.FS
	name string
}

func (d deniedMemoryFile) Open(name string) (fs.File, error) {
	if name == d.name {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return d.FS.Open(name)
}

func TestDeniedMemorySourcePausesDispatch(t *testing.T) {
	p, proc, g := memoryFiles()
	for _, denied := range []string{"memory.max", "tenant/memory.max", "tenant/memory.current"} {
		h, q, err := readLinuxMemory(p, proc, deniedMemoryFile{g, denied})
		if err == nil || h.Known || q != nil || strings.Contains(err.Error(), "tenant") {
			t.Fatal(h, q, err)
		}
		r := run(t, task("a"))
		err = r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: Memory, Observe: func() Observation { return memoryBase().WithLinuxMemory(h, q, memoryProfile()) }})
		if !errors.Is(err, ErrPaused) || r.Admission().Reason != "missing_signal" || r.Status()["a"].Attempts != 0 {
			t.Fatal(err, r.Admission())
		}
	}
}
