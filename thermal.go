package council

// ThermalState is a fresh host assessment for one required thermal source.
// The host applies the device's safety policy before dispatch.
type ThermalState uint8

const (
	ThermalUnknown ThermalState = iota
	ThermalNormal
	ThermalHot
)

// WithThermal combines all required sources on a fresh observation.
// Include ThermalUnknown for missing readings. Any warning still stops
// admission even if another source is unavailable.
func (o Observation) WithThermal(states ...ThermalState) Observation {
	o.Available &^= Thermal
	complete := len(states) > 0
	for _, state := range states {
		switch state {
		case ThermalHot:
			o.PressureSignals |= Thermal
		case ThermalNormal:
			continue
		default:
			complete = false
		}
	}
	if complete {
		o.Available |= Thermal
	}
	return o
}
