package car

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bcesur/diag/internal/protocol"
)

func do(t *testing.T, method, path string) (int, map[string]any) {
	t.Helper()
	resp := Serve(NewSOVDHandler(DefaultFixture()), protocol.Message{ID: "t", Method: method, Path: path})
	if resp.ID != "t" {
		t.Fatalf("id = %q, want t", resp.ID)
	}
	var body map[string]any
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		t.Fatalf("body %q: %v", resp.Body, err)
	}
	return resp.Status, body
}

func items(t *testing.T, body map[string]any) []any {
	t.Helper()
	l, ok := body["items"].([]any)
	if !ok {
		t.Fatalf("no items in %v", body)
	}
	return l
}

func TestComponentsListsThreeWithVersions(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	l := items(t, body)
	if len(l) != 3 {
		t.Fatalf("len = %d, want 3", len(l))
	}
	first := l[0].(map[string]any)
	if first["id"] != "engine" || first["version"] != "4.2.1" {
		t.Fatalf("first = %v", first)
	}
}

func TestEngineFaults(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components/engine/faults")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	f := items(t, body)[0].(map[string]any)
	if f["code"] != "P0301" || f["status"] != "confirmed" {
		t.Fatalf("fault = %v", f)
	}
}

func TestBatteryVoltage(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components/battery/data/voltage")
	if status != 200 || body["value"] != 12.4 || body["unit"] != "V" {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestUnknownComponentIs404(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components/gearbox/faults")
	if status != 404 || body["error"] != "not found" {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestUnroutedPathIsJSON404(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components/engine")
	if status != 404 || body["error"] != "not found" {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestWriteMethodsAreRejected(t *testing.T) {
	for _, m := range []string{"POST", "DELETE"} {
		status, body := do(t, m, "/sovd/v1/components/engine/faults")
		if status != 405 || body["error"] != "method not allowed" {
			t.Fatalf("%s: status %d body %v", m, status, body)
		}
	}
}

func TestSnapshotHasFaultsAndVersions(t *testing.T) {
	s := Snapshot(DefaultFixture())
	if len(s) != 3 {
		t.Fatalf("len = %d", len(s))
	}
	if s[0].Faults[0].Code != "P0301" || s[0].Version != "4.2.1" {
		t.Fatalf("engine = %+v", s[0])
	}
	b, err := json.Marshal(s[2])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"faults":[]`) {
		t.Fatalf("battery json = %s", b)
	}
}

func TestNewParkedCarSignals(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components/engine/data/short_term_fuel_trim")
	if status != 200 || body["value"] != 6.5 || body["unit"] != "%" {
		t.Fatalf("fuel trim: status %d body %v", status, body)
	}
	status, body = do(t, "GET", "/sovd/v1/components/brakes/data/lf_wheel_sensor_status")
	if status != 200 || body["value"] != "open_circuit" {
		t.Fatalf("lf wheel sensor: status %d body %v", status, body)
	}
	status, body = do(t, "GET", "/sovd/v1/components/battery/data/current_draw")
	if status != 200 || body["value"] != -8.5 || body["unit"] != "A" {
		t.Fatalf("current draw: status %d body %v", status, body)
	}
}

func TestLiveValue(t *testing.T) {
	volt := DataItem{ID: "voltage", Name: "Battery voltage", Value: 12.4, Unit: "V"}
	v0, ok := LiveValue(volt, 0).(float64)
	if !ok {
		t.Fatalf("voltage live value type = %T, want float64", LiveValue(volt, 0))
	}
	changed := false
	for tick := 0; tick < 10; tick++ {
		v := LiveValue(volt, tick).(float64)
		if v < 12.0 || v > 12.6 {
			t.Fatalf("tick %d voltage = %v, out of [12.0, 12.6]", tick, v)
		}
		if v != v0 {
			changed = true
		}
	}
	if !changed {
		t.Fatal("voltage did not vary across ticks")
	}

	misfire := DataItem{ID: "cylinder_1_misfire_count", Value: 0}
	prev := -1
	for tick := 0; tick < 10; tick++ {
		cur := LiveValue(misfire, tick).(int)
		if cur < prev {
			t.Fatalf("misfire decreased at tick %d: %d < %d", tick, cur, prev)
		}
		prev = cur
	}
	if prev == 0 {
		t.Fatal("misfire count never incremented across 10 ticks")
	}

	o2 := DataItem{ID: "o2_voltage", Value: 0.45, Unit: "V"}
	for tick := 0; tick < 10; tick++ {
		v := LiveValue(o2, tick).(float64)
		if v < 0.10 || v > 0.90 {
			t.Fatalf("tick %d o2_voltage = %v, out of [0.10, 0.90]", tick, v)
		}
	}

	fluid := DataItem{ID: "brake_fluid_level", Value: "ok"}
	if got := LiveValue(fluid, 5); got != "ok" {
		t.Fatalf("string item changed to %v", got)
	}
}
