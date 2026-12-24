package car

import "testing"

func TestEngineSimInvalidCylinder(t *testing.T) {
	e := NewEngineSim()
	if err := e.SetMisfire(0, true); err == nil {
		t.Fatal("SetMisfire(0) succeeded, want error")
	}
	if err := e.SetMisfire(5, true); err == nil {
		t.Fatal("SetMisfire(5) succeeded, want error")
	}
}

func TestEngineSimHealthyVsMisfire(t *testing.T) {
	e := NewEngineSim()
	e.ClearMisfires()
	if got := e.FaultyCylinders(); len(got) != 0 {
		t.Fatalf("FaultyCylinders = %v, want empty", got)
	}
	for i := 0; i < 20; i++ {
		s := e.Step()
		if s.RPM < 760 || s.RPM > 800 {
			t.Fatalf("step %d healthy RPM = %d, want [760, 800]", i, s.RPM)
		}
		if s.ShortTermFuelTrim < -2.0 || s.ShortTermFuelTrim > 2.0 {
			t.Fatalf("step %d healthy fuel trim = %v, want [-2, 2]", i, s.ShortTermFuelTrim)
		}
		for _, c := range s.Cylinders {
			if c.Misfiring || c.Misfires != 0 {
				t.Fatalf("step %d cyl %d = %+v, want healthy", i, c.ID, c)
			}
		}
	}
}

func TestEngineSimIntermittentBurstsAndCoupledPhysics(t *testing.T) {
	e := NewEngineSim()
	var sawMisfire, sawClean bool
	var misfireRPMs, cleanRPMs []int
	var misfireTrims, cleanTrims []float64
	var last EngineSnapshot

	for i := 0; i < 30; i++ {
		last = e.Step()
		c1 := last.Cylinders[0]
		if c1.Misfiring {
			sawMisfire = true
			misfireRPMs = append(misfireRPMs, last.RPM)
			misfireTrims = append(misfireTrims, last.ShortTermFuelTrim)
		} else {
			sawClean = true
			cleanRPMs = append(cleanRPMs, last.RPM)
			cleanTrims = append(cleanTrims, last.ShortTermFuelTrim)
		}
		for j := 1; j < 4; j++ {
			if last.Cylinders[j].Misfires != 0 || last.Cylinders[j].Misfiring {
				t.Fatalf("healthy cyl %d misfired: %+v", j+1, last.Cylinders[j])
			}
		}
	}
	if !sawMisfire || !sawClean {
		t.Fatalf("want intermittent bursts (both misfire and clean ticks): sawMisfire=%v sawClean=%v", sawMisfire, sawClean)
	}
	if last.Cylinders[0].Misfires == 0 {
		t.Fatal("cyl 1 misfire counter never incremented")
	}
	avgInt := func(xs []int) float64 {
		sum := 0
		for _, v := range xs {
			sum += v
		}
		return float64(sum) / float64(len(xs))
	}
	avgFloat := func(xs []float64) float64 {
		sum := 0.0
		for _, v := range xs {
			sum += v
		}
		return sum / float64(len(xs))
	}
	if avgInt(misfireRPMs) >= avgInt(cleanRPMs) {
		t.Fatalf("misfire avg RPM %.1f >= clean avg RPM %.1f", avgInt(misfireRPMs), avgInt(cleanRPMs))
	}
	if avgFloat(misfireTrims) <= avgFloat(cleanTrims) {
		t.Fatalf("misfire avg fuel trim %.2f <= clean avg fuel trim %.2f", avgFloat(misfireTrims), avgFloat(cleanTrims))
	}
}

func TestEngineSimMultiCylinder(t *testing.T) {
	e := NewEngineSim()
	if err := e.SetMisfire(3, true); err != nil {
		t.Fatal(err)
	}
	var last EngineSnapshot
	for i := 0; i < 30; i++ {
		last = e.Step()
	}
	if last.Cylinders[0].Misfires == 0 || last.Cylinders[2].Misfires == 0 {
		t.Fatalf("expected cyl 1 and 3 misfires > 0, got %+v", last.Cylinders)
	}
	if last.Cylinders[1].Misfires != 0 || last.Cylinders[3].Misfires != 0 {
		t.Fatalf("expected cyl 2 and 4 misfires == 0, got %+v", last.Cylinders)
	}
}

func TestEngineSimClearResetsCountsFaultyFlagAndDTCs(t *testing.T) {
	e := NewEngineSim()
	// Advance until cylinder 1 accumulates misfires.
	for i := 0; i < 10; i++ {
		e.Step()
	}
	if e.Current().Cylinders[0].Misfires == 0 || !e.Current().Cylinders[0].Faulty {
		t.Fatalf("before off/clear: cyl 1 = %+v, want misfires > 0 and faulty=true", e.Current().Cylinders[0])
	}

	// Turning cylinder 1 off clears Faulty immediately while keeping historical count and latched P0301.
	if err := e.SetMisfire(1, false); err != nil {
		t.Fatal(err)
	}
	if e.Current().Cylinders[0].Faulty || e.Current().Cylinders[0].Misfires == 0 {
		t.Fatalf("after misfire 1 off: cyl 1 = %+v, want faulty=false and misfires > 0", e.Current().Cylinders[0])
	}
	if faults := e.Faults(); len(faults) != 1 || faults[0].Code != "P0301" || faults[0].Status != "confirmed" {
		t.Fatalf("after misfire 1 off: faults = %+v, want latched P0301 confirmed", faults)
	}

	// Enabling cylinder 3 starts as pending until its first misfire tick confirms P0303.
	if err := e.SetMisfire(3, true); err != nil {
		t.Fatal(err)
	}
	if faults := e.Faults(); len(faults) != 2 || faults[1].Code != "P0303" || faults[1].Status != "pending" {
		t.Fatalf("before cyl 3 misfires: faults = %+v, want P0303 pending", faults)
	}
	for e.Current().Cylinders[2].Misfires == 0 {
		e.Step()
	}
	if faults := e.Faults(); len(faults) != 2 || faults[1].Code != "P0303" || faults[1].Status != "confirmed" {
		t.Fatalf("after cyl 3 misfires: faults = %+v, want P0303 confirmed", faults)
	}

	// ClearMisfires resets faulty flags, counters, and all engine DTCs.
	e.ClearMisfires()
	for _, c := range e.Current().Cylinders {
		if c.Faulty || c.Misfiring || c.Misfires != 0 {
			t.Fatalf("after ClearMisfires: cyl %d = %+v, want clean 0", c.ID, c)
		}
	}
	if faults := e.Faults(); len(faults) != 0 {
		t.Fatalf("after ClearMisfires: faults = %+v, want empty", faults)
	}
}
