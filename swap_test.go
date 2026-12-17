package council

import (
	"context"
	"errors"
	"math"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestSwapCounters(t *testing.T) {
	for _, tc := range []struct {
		platform, raw string
		valid         bool
	}{
		{"darwin", "Pages free: 50.\nSwapins: 12.\nSwapouts: 7.\n", true},
		{"linux", "pswpout 7\npgpgin 30\npswpin 12\n", true},
		{"darwin", "Pageins: 12.\nPageouts: 7.", false},
		{"darwin", "Swapins: 12.\nSwapouts: 7..", false},
		{"linux", "pswpout 7\npswpin 12\npswpin 12", false},
		{"linux", "pswpout 7", false},
		{"linux", "pswpin 12\npswpout -7", false},
		{"linux", "pswpin 12\npswpout 7.", false},
		{"linux", "pswpin 18446744073709551616\npswpout 7", false},
		{"linux", "pswpin 12\npswpout 7 extra", false},
	} {
		s, err := parseSwap(tc.platform, tc.raw)
		if tc.valid {
			if err != nil || s.At.IsZero() || s.In != 12 || s.Out != 7 {
				t.Fatal(tc, s, err)
			}
		} else if err == nil || s != (SwapCounters{}) {
			t.Fatal(tc, s, err)
		}
	}
}

func TestSwapActivity(t *testing.T) {
	start := time.Unix(100, 0)
	end := start.Add(time.Second)
	before := SwapCounters{At: start, In: 12, Out: 7}
	for _, tc := range []struct {
		name            string
		after           SwapCounters
		known, pressure bool
	}{
		{"unchanged", SwapCounters{At: end, In: 12, Out: 7}, true, false},
		{"read", SwapCounters{At: end, In: 13, Out: 7}, true, true},
		{"write", SwapCounters{At: end, In: 12, Out: math.MaxUint64}, true, true},
		{"reset", SwapCounters{At: end, In: 11, Out: 8}, false, false},
		{"reset out", SwapCounters{At: end, In: 13, Out: 6}, false, false},
		{"same sample", before, false, false},
		{"older", SwapCounters{At: start.Add(-time.Second), In: 13, Out: 7}, false, false},
		{"unavailable", SwapCounters{}, false, false},
	} {
		base := Observation{Sample: sample(), Available: Memory | Swap, PressureSignals: Thermal}
		o := base.WithSwap(before, tc.after)
		if (o.Available&Swap != 0) != tc.known || (o.PressureSignals&Swap != 0) != tc.pressure || o.Available&Memory == 0 || o.PressureSignals&Thermal == 0 || !reflect.DeepEqual(o.Sample, sample()) {
			t.Fatal(tc.name, o)
		}
	}
}

func TestSwapDispatch(t *testing.T) {
	r := run(t, task("a"))
	ctx := t.Context()
	s := sample()
	before := SwapCounters{At: time.Unix(100, 0)}
	after := SwapCounters{At: before.At.Add(time.Second), Out: 1}
	var first SwapCounters
	m := Monitor{Required: Swap, Observe: func() Observation { return (Observation{Sample: s}).WithSwap(first, after) }}
	calls := 0
	p := fake(func(_ context.Context, e Envelope) (string, error) { calls++; return e.Task, nil })
	paused := func(reason string) {
		t.Helper()
		err := r.ExecuteMonitored(ctx, p, domain{}, m)
		if !errors.Is(err, ErrPaused) || r.Admission().Reason != reason || calls != 0 || r.Status()["a"].Attempts != 0 {
			t.Fatal(err, r.Admission(), calls)
		}
	}
	paused("missing_signal")
	first = before
	s.Window++
	paused("pressure")
	first = after
	after.At = after.At.Add(time.Second)
	paused("recovery")
	s.Window++
	if err := r.ExecuteMonitored(ctx, p, domain{}, m); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestSwapCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if s, err := ReadSwap(ctx); !errors.Is(err, context.Canceled) || s != (SwapCounters{}) {
		t.Fatal(s, err)
	}
}

func TestSwapNative(t *testing.T) {
	if os.Getenv("HC_TEST_SWAP") != "1" {
		t.Skip("opt-in native swap check")
	}
	a, err := ReadSwap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ReadSwap(t.Context())
	if err != nil || (Observation{}).WithSwap(a, b).Available != Swap {
		t.Fatal(runtime.GOOS, a, b, err)
	}
}
