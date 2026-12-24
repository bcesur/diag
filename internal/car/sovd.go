package car

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/bcesur/diag/internal/protocol"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

// NewSOVDHandler serves the read-only SOVD routes, reading live engine items
// from engine when non-nil.
func NewSOVDHandler(f []FixtureComponent, engine *EngineSim) http.Handler {
	find := func(id string) *FixtureComponent {
		for i := range f {
			if f[i].ID == id {
				return &f[i]
			}
		}
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /version-info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"sovd_info": []map[string]any{
				{
					"version":  "1.0.0",
					"base_uri": "/sovd/v1",
					"vendor_info": map[string]string{
						"name":    "diag-poc",
						"version": "0.1.0",
					},
				},
			},
		})
	})
	mux.HandleFunc("GET /sovd/v1/components", func(w http.ResponseWriter, r *http.Request) {
		items := []map[string]string{}
		for _, c := range f {
			items = append(items, map[string]string{"id": c.ID, "name": c.Name, "version": c.Version})
		}
		writeJSON(w, 200, map[string]any{"items": items})
	})
	mux.HandleFunc("GET /sovd/v1/components/{component}/faults", func(w http.ResponseWriter, r *http.Request) {
		c := find(r.PathValue("component"))
		if c == nil {
			notFound(w)
			return
		}
		faults := append([]protocol.Fault{}, c.Faults...)
		if engine != nil && c.ID == "engine" {
			faults = engine.Faults()
		}
		writeJSON(w, 200, map[string]any{"items": faults})
	})
	mux.HandleFunc("GET /sovd/v1/components/{component}/data", func(w http.ResponseWriter, r *http.Request) {
		c := find(r.PathValue("component"))
		if c == nil {
			notFound(w)
			return
		}
		items := []map[string]string{}
		for _, d := range c.Data {
			items = append(items, map[string]string{"id": d.ID, "name": d.Name})
		}
		writeJSON(w, 200, map[string]any{"items": items})
	})
	mux.HandleFunc("GET /sovd/v1/components/{component}/data/{item}", func(w http.ResponseWriter, r *http.Request) {
		if c := find(r.PathValue("component")); c != nil {
			for _, d := range c.Data {
				if d.ID == r.PathValue("item") {
					val := d.Value
					if engine != nil && c.ID == "engine" {
						if live, ok := engineItemValue(engine.Current(), d.ID); ok {
							val = live
						}
					}
					writeJSON(w, 200, map[string]any{"id": d.ID, "value": val, "unit": d.Unit})
					return
				}
			}
		}
		notFound(w)
	})
	return mux
}

// Serve runs req through h and returns the response message. Non-JSON bodies
// (ServeMux's plain-text 404/405) become {"error":"<status text>"}.
func Serve(h http.Handler, req protocol.Message) protocol.Message {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(req.Method, req.Path, nil))
	body := rec.Body.Bytes()
	if !json.Valid(body) {
		body, _ = json.Marshal(map[string]string{"error": strings.ToLower(http.StatusText(rec.Code))})
	}
	return protocol.Message{Type: protocol.TypeResponse, ID: req.ID, Status: rec.Code, Body: body}
}
