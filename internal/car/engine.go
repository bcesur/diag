package car

import (
	"fmt"
	"math"
	"sync"

	"github.com/bcesur/diag/internal/protocol"
)

// firingOrder is the standard inline-4 firing sequence.
var firingOrder = []int{1, 3, 4, 2}

// burstPattern produces realistic intermittent 1–2 cycle misfire bursts separated by clean cycles.
var burstPattern = []bool{false, true, true, false, false, false, true, false, false, true, true, false}

type CylinderState struct {
	ID        int  `json:"id"`
	Misfires  int  `json:"misfires"`
	Misfiring bool `json:"misfiring"`
	Faulty    bool `json:"faulty"`
}

type EngineSnapshot struct {
	FiringOrder       []int            `json:"firing_order"`
	ActiveCylinder    int              `json:"active_cylinder"`
	RPM               int              `json:"rpm"`
	CoolantTemp       float64          `json:"coolant_temp"`
	ShortTermFuelTrim float64          `json:"short_term_fuel_trim"`
	O2Voltage         float64          `json:"o2_voltage"`
	Cylinders         [4]CylinderState `json:"cylinders"`
}

// EngineSim simulates an inline-4 engine with toggleable per-cylinder intermittent misfires.
type EngineSim struct {
	mu        sync.Mutex
	faults    [4]bool
	confirmed [4]bool
	misfires  [4]int
	tick      int
	last      EngineSnapshot
}

// NewEngineSim creates an inline-4 simulator with Cylinder 1 misfire enabled and confirmed (matching P0301).
func NewEngineSim() *EngineSim {
	e := &EngineSim{
		faults:    [4]bool{true, false, false, false},
		confirmed: [4]bool{true, false, false, false},
	}
	e.last = e.compute(0, false)
	return e
}

func (e *EngineSim) SetMisfire(cyl int, on bool) error {
	if cyl < 1 || cyl > 4 {
		return fmt.Errorf("cylinder must be 1..4, got %d", cyl)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.faults[cyl-1] = on
	e.last.Cylinders[cyl-1].Faulty = on
	if !on {
		e.last.Cylinders[cyl-1].Misfiring = false
	}
	return nil
}

func (e *EngineSim) ClearMisfires() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.faults = [4]bool{}
	e.confirmed = [4]bool{}
	e.misfires = [4]int{}
	e.last = e.compute(e.tick, false)
}

// Faults returns active and latched misfire DTCs (P0301–P0304): confirmed once a
// misfire has latched, or pending when newly enabled before its first misfire tick.
func (e *EngineSim) Faults() []protocol.Fault {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []protocol.Fault{}
	for i := 0; i < 4; i++ {
		var status string
		switch {
		case e.confirmed[i]:
			status = "confirmed"
		case e.faults[i]:
			status = "pending"
		default:
			continue
		}
		out = append(out, protocol.Fault{
			Code:        fmt.Sprintf("P030%d", i+1),
			Description: fmt.Sprintf("Cylinder %d misfire detected", i+1),
			Status:      status,
		})
	}
	return out
}

func (e *EngineSim) FaultyCylinders() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []int
	for i, on := range e.faults {
		if on {
			out = append(out, i+1)
		}
	}
	return out
}

func (e *EngineSim) Current() EngineSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.last
}

func (e *EngineSim) Step() EngineSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tick++
	e.last = e.compute(e.tick, true)
	return e.last
}

func (e *EngineSim) compute(tick int, advance bool) EngineSnapshot {
	round1 := func(v float64) float64 { return math.Round(v*10) / 10 }
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }

	var cyls [4]CylinderState
	misfiringNow := 0
	for i := 0; i < 4; i++ {
		mis := false
		if advance && e.faults[i] && burstPattern[(tick+i*3)%len(burstPattern)] {
			mis = true
			e.misfires[i]++
			e.confirmed[i] = true
			misfiringNow++
		}
		cyls[i] = CylinderState{ID: i + 1, Misfires: e.misfires[i], Misfiring: mis, Faulty: e.faults[i]}
	}

	wave := math.Sin(float64(tick) * 0.6)
	rpm := 780 + int(math.Round(8*wave)) - misfiringNow*55
	trim := round1(0.6 * math.Sin(float64(tick)*0.5))
	o2 := round2(0.50 + 0.34*math.Sin(float64(tick)*1.1))
	if misfiringNow > 0 {
		trim = round1(5.8 + 1.8*float64(misfiringNow-1) + 0.5*wave)
		o2 = round2(0.18 + 0.04*math.Sin(float64(tick)*1.3))
	}
	coolant := round1(88.0 + 0.4*math.Sin(float64(tick)*0.3))

	return EngineSnapshot{
		FiringOrder:       append([]int{}, firingOrder...),
		ActiveCylinder:    firingOrder[tick%len(firingOrder)],
		RPM:               rpm,
		CoolantTemp:       coolant,
		ShortTermFuelTrim: trim,
		O2Voltage:         o2,
		Cylinders:         cyls,
	}
}

func engineItemValue(snap EngineSnapshot, id string) (any, bool) {
	switch id {
	case "live_engine":
		return snap, true
	case "engine_speed":
		return snap.RPM, true
	case "coolant_temp":
		return snap.CoolantTemp, true
	case "short_term_fuel_trim":
		return snap.ShortTermFuelTrim, true
	case "o2_voltage":
		return snap.O2Voltage, true
	case "cylinder_1_misfire_count":
		return snap.Cylinders[0].Misfires, true
	case "cylinder_2_misfire_count":
		return snap.Cylinders[1].Misfires, true
	case "cylinder_3_misfire_count":
		return snap.Cylinders[2].Misfires, true
	case "cylinder_4_misfire_count":
		return snap.Cylinders[3].Misfires, true
	default:
		return nil, false
	}
}
