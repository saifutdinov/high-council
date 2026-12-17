package council

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ReadIO reads system-wide Linux PSI outside the dispatcher. It does not
// measure an individual device or cgroup. Other platforms return unknown.
func ReadIO() (IOCounters, error) {
	if runtime.GOOS != "linux" {
		return IOCounters{}, errors.ErrUnsupported
	}
	return readIO(os.DirFS("/proc"))
}

func readIO(proc fs.FS) (IOCounters, error) {
	raw, err := fs.ReadFile(proc, "pressure/io")
	if err != nil {
		return IOCounters{}, errors.New("IO pressure unavailable")
	}
	invalid := errors.New("invalid or incomplete IO pressure counters")
	lines, complete := strings.CutSuffix(string(raw), "\n")
	if !complete {
		return IOCounters{}, invalid
	}
	var result IOCounters
	for line := range strings.SplitSeq(lines, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "some" {
			continue
		}
		// Only the cumulative some total measures the interval used by WithIO.
		if !result.At.IsZero() || len(fields) != 5 || !strings.HasPrefix(fields[1], "avg10=") || !strings.HasPrefix(fields[2], "avg60=") || !strings.HasPrefix(fields[3], "avg300=") {
			return IOCounters{}, invalid
		}
		value, ok := strings.CutPrefix(fields[4], "total=")
		total, err := strconv.ParseUint(value, 10, 64)
		if !ok || err != nil {
			return IOCounters{}, invalid
		}
		result = IOCounters{At: time.Now(), StallMicros: total}
	}
	if result.At.IsZero() {
		return IOCounters{}, invalid
	}
	return result, nil
}
