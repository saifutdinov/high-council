package council

import (
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
)

func TestDarwinThermalLevels(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want ThermalState
		ok   bool
	}{
		{"0\n", ThermalNormal, true},
		{"1\n", ThermalNormal, true},
		{"2\n", ThermalHot, true},
		{"3\n", ThermalHot, true},
		{"4\n", ThermalUnknown, false},
		{"-1\n", ThermalUnknown, false},
		{"0", ThermalUnknown, false},
		{"0\n0\n", ThermalUnknown, false},
		{"undefined\n", ThermalUnknown, false},
		{"", ThermalUnknown, false},
	} {
		got, err := parseDarwinThermal(tc.raw)
		if got != tc.want || (err == nil) != tc.ok {
			t.Fatal(tc, got, err)
		}
	}
}

func TestCancelledThermal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if s, err := ReadThermal(ctx); s != ThermalUnknown || !errors.Is(err, context.Canceled) {
		t.Fatal(s, err)
	}
}

func TestThermalNative(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if s, err := ReadThermal(t.Context()); s != ThermalUnknown || !errors.Is(err, errors.ErrUnsupported) {
			t.Fatal(s, err)
		}
		return
	}
	if os.Getenv("HC_TEST_THERMAL") != "1" {
		t.Skip("requires macOS thermal state")
	}
	s, err := ReadThermal(t.Context())
	if err != nil || s == ThermalUnknown {
		t.Fatal(s, err)
	}
	t.Logf("thermal_state=%d", s)
}
