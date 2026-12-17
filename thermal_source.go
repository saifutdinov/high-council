package council

import (
	"context"
	"errors"
	"runtime"
	"time"
)

// ReadThermal reports the macOS system thermal state outside the dispatcher.
// Serious and critical are hot. Other platforms return unknown, and the host
// supplies its own readings to WithThermal.
func ReadThermal(ctx context.Context) (ThermalState, error) {
	if err := ctx.Err(); err != nil {
		return ThermalUnknown, err
	}
	if runtime.GOOS != "darwin" {
		return ThermalUnknown, errors.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// NSProcessInfo returns an explicit level. notifyutil and pmset print the
	// same output for "nominal" and "no such source".
	raw, err := darwinReading(ctx, "thermal", "/usr/bin/osascript", "-l", "JavaScript", "-e",
		`ObjC.import("Foundation"); $.NSProcessInfo.processInfo.thermalState`)
	if err != nil {
		return ThermalUnknown, err
	}
	return parseDarwinThermal(raw)
}

// NSProcessInfoThermalState: 0 nominal, 1 fair, 2 serious, 3 critical.
func parseDarwinThermal(raw string) (ThermalState, error) {
	switch raw {
	case "0\n", "1\n":
		return ThermalNormal, nil
	case "2\n", "3\n":
		return ThermalHot, nil
	}
	return ThermalUnknown, errors.New("invalid Darwin thermal state")
}
