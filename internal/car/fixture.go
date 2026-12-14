// Package car holds the simulated car's SOVD data and request handler.
package car

import "github.com/bcesur/diag/internal/protocol"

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
				{ID: "engine_speed", Name: "Engine speed", Value: 0, Unit: "rpm"},
			},
		},
		{
			Component: protocol.Component{
				ID: "brakes", Name: "Brake control module", Version: "2.0.3",
				Faults: []protocol.Fault{{Code: "C0035", Description: "Left front wheel speed sensor circuit", Status: "pending"}},
			},
			Data: []DataItem{
				{ID: "brake_fluid_level", Name: "Brake fluid level", Value: "ok", Unit: ""},
			},
		},
		{
			Component: protocol.Component{ID: "battery", Name: "Battery management system", Version: "1.7.0"},
			Data: []DataItem{
				{ID: "voltage", Name: "Battery voltage", Value: 12.4, Unit: "V"},
				{ID: "state_of_charge", Name: "State of charge", Value: 81, Unit: "%"},
			},
		},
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
