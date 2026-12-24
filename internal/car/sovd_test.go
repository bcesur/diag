package car

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bcesur/diag/internal/protocol"
)

func do(t *testing.T, method, path string) (int, map[string]any) {
	t.Helper()
	resp := Serve(NewSOVDHandler(DefaultFixture(), NewEngineSim()), protocol.Message{ID: "t", Method: method, Path: path})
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

func TestVersionInfo(t *testing.T) {
	status, body := do(t, "GET", "/version-info")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	info, ok := body["sovd_info"].([]any)
	if !ok || len(info) != 1 {
		t.Fatalf("sovd_info = %v", body["sovd_info"])
	}
	v := info[0].(map[string]any)
	if v["version"] != "1.0.0" || v["base_uri"] != "/sovd/v1" {
		t.Fatalf("entry = %v", v)
	}
	vendor, ok := v["vendor_info"].(map[string]any)
	if !ok || vendor["name"] != "diag-poc" {
		t.Fatalf("vendor_info = %v", v["vendor_info"])
	}
	status, _ = do(t, "POST", "/version-info")
	if status != 405 {
		t.Fatalf("POST /version-info status = %d, want 405", status)
	}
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

	// Dynamic engine faults reflect EngineSim SetMisfire and ClearMisfires.
	eng := NewEngineSim()
	h := NewSOVDHandler(DefaultFixture(), eng)
	if err := eng.SetMisfire(3, true); err != nil {
		t.Fatal(err)
	}
	resp := Serve(h, protocol.Message{ID: "t2", Method: "GET", Path: "/sovd/v1/components/engine/faults"})
	if !strings.Contains(string(resp.Body), `"P0303"`) {
		t.Fatalf("after SetMisfire(3, true), body = %s, want P0303", resp.Body)
	}
	eng.ClearMisfires()
	resp = Serve(h, protocol.Message{ID: "t3", Method: "GET", Path: "/sovd/v1/components/engine/faults"})
	if !strings.Contains(string(resp.Body), `"items":[]`) {
		t.Fatalf("after ClearMisfires, body = %s, want empty items", resp.Body)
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

func TestEmptyFaultsIsJSONArray(t *testing.T) {
	resp := Serve(NewSOVDHandler(DefaultFixture(), NewEngineSim()), protocol.Message{ID: "t", Method: "GET", Path: "/sovd/v1/components/battery/faults"})
	if resp.Status != 200 || !strings.Contains(string(resp.Body), `"items":[]`) {
		t.Fatalf("battery faults = %d %s", resp.Status, resp.Body)
	}
}

func TestNewParkedCarSignals(t *testing.T) {
	status, body := do(t, "GET", "/sovd/v1/components/engine/data/short_term_fuel_trim")
	if status != 200 || body["value"] != 0.0 || body["unit"] != "%" {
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

	draw := DataItem{ID: "current_draw", Value: -8.5, Unit: "A"}
	for tick := 0; tick < 10; tick++ {
		v := LiveValue(draw, tick).(float64)
		if v < -9.0 || v > -8.0 {
			t.Fatalf("tick %d current_draw = %v, out of [-9.0, -8.0]", tick, v)
		}
	}

	fluid := DataItem{ID: "brake_fluid_level", Value: "ok"}
	if got := LiveValue(fluid, 5); got != "ok" {
		t.Fatalf("string item changed to %v", got)
	}
}
