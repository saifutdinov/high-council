package council

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"testing"
	"testing/fstest"
	"time"
)

func TestIOPressureSource(t *testing.T) {
	const some = "some avg10=0.00 avg60=0.00 avg300=0.00 total="
	const full = "full avg10=0.00 avg60=0.00 avg300=0.00 total=42\n"
	for _, tc := range []struct {
		raw  string
		want uint64
		ok   bool
	}{
		{some + "1234567\n" + full, 1234567, true},
		{some + "0\n", 0, true},
		{full, 0, false},
		{some + "1\n" + some + "2\n", 0, false},
		{some + "1 total=2\n", 0, false},
		{some + "-1\n", 0, false},
		{some + "18446744073709551616\n", 0, false},
		{some + "12", 0, false},
		{"some avg10=0.00\n" + full, 0, false},
	} {
		s, err := readIO(fstest.MapFS{"pressure/io": fixtureFile(tc.raw)})
		if (err == nil) != tc.ok || s.At.IsZero() == tc.ok || s.StallMicros != tc.want {
			t.Fatal(tc, s, err)
		}
	}
}

func TestUnavailableIOStopsDispatch(t *testing.T) {
	for _, source := range []fs.FS{fstest.MapFS{}, deniedMemoryFile{fstest.MapFS{}, "pressure/io"}} {
		s, err := readIO(source)
		if err == nil || s != (IOCounters{}) {
			t.Fatal(s, err)
		}
		r := run(t, task("a"))
		err = r.ExecuteMonitored(t.Context(), nil, nil, Monitor{Required: IO, Observe: func() Observation {
			return (Observation{Sample: sample(), Available: Disk | IO}).WithIO(IOCounters{At: time.Unix(100, 0)}, s, 100)
		}})
		if !errors.Is(err, ErrPaused) || r.Admission().Missing != IO || r.Admission().Reason != "missing_signal" || r.Status()["a"].Attempts != 0 {
			t.Fatal(err, r.Admission())
		}
	}
}

func TestIONative(t *testing.T) {
	if runtime.GOOS != "linux" {
		if s, err := ReadIO(); !errors.Is(err, errors.ErrUnsupported) || s != (IOCounters{}) {
			t.Fatal(s, err)
		}
		return
	}
	if os.Getenv("HC_TEST_IO") != "1" {
		t.Skip("requires Linux PSI")
	}
	s, err := ReadIO()
	if err != nil || s.At.IsZero() {
		t.Fatal(s, err)
	}
	t.Logf("stall_micros=%d", s.StallMicros)
}
