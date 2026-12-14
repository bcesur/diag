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
