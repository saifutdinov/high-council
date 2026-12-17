//go:build darwin || linux

package council

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDiskBytes(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		blocks, avail, unit, total, available uint64
	}{
		{"reserved blocks", 10, 3, 4096, 40960, 12288},
		{"full", 10, 0, 512, 5120, 0},
		{"boundary", math.MaxUint64 / 2, 1, 2, math.MaxUint64 - 1, 2},
		{"overflow", math.MaxUint64/2 + 1, 1, 2, 0, 0},
		{"bad available", 1, 2, 4096, 0, 0},
		{"no blocks", 0, 0, 512, 0, 0},
		{"no unit", 5, 3, 0, 0, 0},
	} {
		d, err := diskBytes(tc.blocks, tc.avail, tc.unit)
		if (err == nil) != (tc.total != 0) || d.Known != (tc.total != 0) || d.Total != tc.total || d.Available != tc.available {
			t.Fatal(tc.name, d, err)
		}
	}
}

func TestDiskMissingPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-volume")
	d, err := ReadDisk(path)
	if err == nil || strings.Contains(err.Error(), "private-volume") || d.Known || d.Total != 0 || d.Available != 0 {
		t.Fatal(d, err)
	}
	r := run(t, task("a"))
	err = r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: Disk, Observe: func() Observation { return (Observation{Sample: sample(), Available: Disk}).WithDisk(d) }})
	if !errors.Is(err, ErrPaused) || r.Admission().Reason != "missing_signal" || r.Status()["a"].Attempts != 0 {
		t.Fatal(err, r.Admission())
	}
}

func TestDiskNative(t *testing.T) {
	path := t.TempDir()
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		t.Fatal(err)
	}
	d, err := ReadDisk(path)
	if err != nil || !d.Known || d.Total == 0 || d.Total != stat.Blocks*diskBlockSize(stat) || d.Available > d.Total {
		t.Fatal(d, err)
	}
	t.Logf("total=%d available=%d", d.Total, d.Available)
	d.Reserve = 1
	d.Peak = []uint64{1}
	d.Ceiling = 1
	r := run(t, task("a"))
	calls := 0
	p := fake(func(_ context.Context, e Envelope) (string, error) { calls++; return e.Task, nil })
	err = r.ExecuteMonitored(t.Context(), p, domain{}, Monitor{Required: Disk, Observe: func() Observation { return (Observation{Sample: sample()}).WithDisk(d) }})
	if d.Available >= 2 {
		if err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
	} else if !errors.Is(err, ErrPaused) || calls != 0 {
		t.Fatal(err, calls)
	}
	if os.Getenv("HC_TEST_READONLY_ROOT") == "1" {
		root, err := ReadDisk("/")
		if err != nil || !root.Known || root.Available != 0 {
			t.Fatal(root, err)
		}
	}
}
