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
