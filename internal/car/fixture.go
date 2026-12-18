// Package car holds the simulated car's SOVD data and request handler.
package car

import (
	"math"

	"github.com/bcesur/diag/internal/protocol"
)

type DataItem struct {
	ID    string
	Name  string
	Value any
	Unit  string
}

type FixtureComponent struct {
	protocol.Component
	Data []DataItem
}

func DefaultFixture() []FixtureComponent {
	return []FixtureComponent{
		{
			Component: protocol.Component{
				ID: "engine", Name: "Engine control module", Version: "4.2.1",
				Faults: []protocol.Fault{{Code: "P0301", Description: "Cylinder 1 misfire detected", Status: "confirmed"}},
			},
			Data: []DataItem{
				{ID: "coolant_temp", Name: "Coolant temperature", Value: 88, Unit: "°C"},
				{ID: "engine_speed", Name: "Engine speed", Value: 780, Unit: "rpm"},
				{ID: "short_term_fuel_trim", Name: "Short-term fuel trim", Value: 6.5, Unit: "%"},
				{ID: "o2_voltage", Name: "O2 sensor voltage", Value: 0.45, Unit: "V"},
				{ID: "cylinder_1_misfire_count", Name: "Cylinder 1 misfire count", Value: 0, Unit: "count"},
				{ID: "cylinder_2_misfire_count", Name: "Cylinder 2 misfire count", Value: 0, Unit: "count"},
				{ID: "cylinder_3_misfire_count", Name: "Cylinder 3 misfire count", Value: 0, Unit: "count"},
				{ID: "cylinder_4_misfire_count", Name: "Cylinder 4 misfire count", Value: 0, Unit: "count"},
				{ID: "live_engine", Name: "Live inline-4 engine state", Value: NewEngineSim().Current(), Unit: ""},
			},
		},
		{
			Component: protocol.Component{
				ID: "brakes", Name: "Brake control module", Version: "2.0.3",
				Faults: []protocol.Fault{{Code: "C0035", Description: "Left front wheel speed sensor circuit", Status: "pending"}},
			},
			Data: []DataItem{
				{ID: "brake_fluid_level", Name: "Brake fluid level", Value: "ok", Unit: ""},
				{ID: "brake_line_pressure", Name: "Brake line pressure", Value: 0.0, Unit: "bar"},
				{ID: "lf_wheel_sensor_status", Name: "Left front wheel sensor status", Value: "open_circuit", Unit: ""},
			},
		},
		{
			Component: protocol.Component{ID: "battery", Name: "Battery management system", Version: "1.7.0"},
			Data: []DataItem{
				{ID: "voltage", Name: "Battery voltage", Value: 12.4, Unit: "V"},
				{ID: "state_of_charge", Name: "State of charge", Value: 81, Unit: "%"},
				{ID: "current_draw", Name: "Ignition current draw", Value: -8.5, Unit: "A"},
			},
		},
	}
}

// LiveValue returns a deterministic simulated live reading for item at the given tick.
func LiveValue(item DataItem, tick int) any {
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	wave := math.Sin(float64(tick) * 0.7)
	switch item.ID {
	case "cylinder_1_misfire_count":
		base, _ := item.Value.(int)
		return base + tick/3
	case "o2_voltage":
		return round2(0.50 + 0.35*math.Sin(float64(tick)*1.1))
	case "voltage":
		base, _ := item.Value.(float64)
		sag := math.Min(float64(tick)*0.005, 0.12)
		return round2(base - sag + 0.03*wave)
	case "engine_speed":
		base, _ := item.Value.(int)
		if base == 0 {
			return 0
		}
		return base + int(math.Round(18*wave))
	case "coolant_temp":
		base, _ := item.Value.(int)
		return round2(float64(base) + 0.4*wave)
	case "short_term_fuel_trim":
		base, _ := item.Value.(float64)
		return round2(base + 0.8*wave)
	case "current_draw":
		base, _ := item.Value.(float64)
		return round2(base + 0.35*wave)
	}
	switch v := item.Value.(type) {
	case float64:
		return round2(v + 0.1*wave)
	case int:
		return v
	default:
		return item.Value
	}
}

// Snapshot returns the components with versions and faults; Faults is never nil.
func Snapshot(f []FixtureComponent) []protocol.Component {
	out := make([]protocol.Component, len(f))
	for i, c := range f {
		out[i] = c.Component
		out[i].Faults = append([]protocol.Fault{}, c.Faults...)
	}
	return out
}
