package session

import "testing"

func TestAllowed(t *testing.T) {
	ok := []string{"/version-info", "/sovd/v1/components", "/sovd/v1/components/engine/faults", "/sovd/v1/components/battery/data", "/sovd/v1/components/battery/data/voltage"}
	bad := []string{"/version-info/extra", "/version-info?x=1", "/sovd/v1/components/../admin", "/sovd/v1/components/%2e%2e/faults", "/sovd/v1/components/engine/faults?x=1",
		"/sovd/v1/components/engine/operations/reset", "/sovd/v1/components/engine/faults/", "/other",
		"/sovd/v1/components/engine", "/sovd/v1/components/engine/faults/extra"}
	for _, p := range ok {
		if !Allowed("GET", p) {
			t.Errorf("Allowed(GET, %q) = false, want true", p)
		}
	}
	for _, p := range bad {
		if Allowed("GET", p) {
			t.Errorf("Allowed(GET, %q) = true, want false", p)
		}
	}
	for _, m := range []string{"POST", "DELETE"} {
		for _, p := range []string{ok[0], ok[2]} {
			if Allowed(m, p) {
				t.Errorf("Allowed(%s, %q) = true, want false", m, p)
			}
		}
	}
}

func TestAllowedDataItem(t *testing.T) {
	ok := []string{"/sovd/v1/components/battery/data/voltage", "/sovd/v1/components/engine/data/cylinder_1_misfire_count"}
	bad := []string{
		"/version-info", "/sovd/v1/components", "/sovd/v1/components/engine/faults", "/sovd/v1/components/battery/data",
		"/sovd/v1/components/battery/data/voltage/extra", "/sovd/v1/components/battery/data/../faults",
	}
	for _, p := range ok {
		if !AllowedDataItem(p) {
			t.Errorf("AllowedDataItem(%q) = false, want true", p)
		}
	}
	for _, p := range bad {
		if AllowedDataItem(p) {
			t.Errorf("AllowedDataItem(%q) = true, want false", p)
		}
	}
}
