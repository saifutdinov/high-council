package council

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// SwapCounters holds cumulative system swap-in and swap-out page counts.
// A zero At marks an unavailable sample. Keep samples local to one host boot.
type SwapCounters struct {
	At      time.Time
	In, Out uint64
}

// ReadSwap returns one snapshot. Poll outside the dispatcher and keep
// consecutive readings, including the zero result on failure.
func ReadSwap(ctx context.Context) (SwapCounters, error) {
	if err := ctx.Err(); err != nil {
		return SwapCounters{}, err
	}
	var raw string
	switch runtime.GOOS {
	case "darwin":
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		text, err := darwinReading(ctx, "swap", "/usr/bin/vm_stat")
		if err != nil {
			return SwapCounters{}, err
		}
		raw = text
	case "linux":
		data, err := os.ReadFile("/proc/vmstat")
		if err != nil {
			return SwapCounters{}, errors.New("swap counters unavailable")
		}
		raw = string(data)
	default:
		return SwapCounters{}, errors.New("unsupported swap source")
	}
	if err := ctx.Err(); err != nil {
		return SwapCounters{}, err
	}
	return parseSwap(runtime.GOOS, raw)
}

func parseSwap(platform, raw string) (SwapCounters, error) {
	invalid := errors.New("invalid or incomplete swap counters")
	in, out := "pswpin", "pswpout"
	if platform == "darwin" {
		in, out = "Swapins:", "Swapouts:"
	}
	var s SwapCounters
	seen := make(map[string]bool, 2)
	for line := range strings.SplitSeq(raw, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != in && f[0] != out {
			continue
		}
		if len(f) != 2 || seen[f[0]] {
			return SwapCounters{}, invalid
		}
		seen[f[0]] = true
		value := f[1]
		if platform == "darwin" {
			var ok bool
			value, ok = strings.CutSuffix(value, ".")
			if !ok {
				return SwapCounters{}, invalid
			}
		}
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return SwapCounters{}, invalid
		}
		if f[0] == in {
			s.In = n
		} else {
			s.Out = n
		}
	}
	if len(seen) != 2 {
		return SwapCounters{}, invalid
	}
	s.At = time.Now()
	return s, nil
}

// WithSwap marks any transfer in the observation window as pressure.
// Use a fresh observation and require Swap for fail-closed admission.
func (o Observation) WithSwap(before, after SwapCounters) Observation {
	o.Available &^= Swap
	if before.At.IsZero() || after.At.IsZero() || !after.At.After(before.At) || after.In < before.In || after.Out < before.Out {
		return o
	}
	o.Available |= Swap
	if after.In > before.In || after.Out > before.Out {
		o.PressureSignals |= Swap
	}
	return o
}
