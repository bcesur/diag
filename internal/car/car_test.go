package car_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bcesur/diag/internal/car"
	"github.com/bcesur/diag/internal/protocol"
	"github.com/bcesur/diag/internal/session"
	"github.com/bcesur/diag/internal/testenv"
)

const vin = "TSTCAR00000000001"

type fakeScreen struct {
	codes     chan string
	connected chan string
	ended     chan string
}

func newScreen() *fakeScreen {
	return &fakeScreen{codes: make(chan string, 1), connected: make(chan string, 1), ended: make(chan string, 1)}
}
func (s *fakeScreen) ShowCode(code string, _ time.Time) { s.codes <- code }
func (s *fakeScreen) ShowConnected(tech string)         { s.connected <- tech }
func (s *fakeScreen) ShowEnded(reason string)           { s.ended <- reason }

func TestRefusesWhenNotParked(t *testing.T) {
	_, err := car.RunSession(context.Background(), "wss://unused", nil, &car.Car{VIN: vin, Gear: "D", BatteryVolts: 12.4}, nil, newScreen())
	if !errors.Is(err, car.ErrNotParked) {
		t.Fatalf("err = %v, want ErrNotParked", err)
	}
}

func TestRefusesOnLowBattery(t *testing.T) {
	_, err := car.RunSession(context.Background(), "wss://unused", nil, &car.Car{VIN: vin, Gear: "P", BatteryVolts: 11.5}, nil, newScreen())
	if !errors.Is(err, car.ErrLowBattery) {
		t.Fatalf("err = %v, want ErrLowBattery", err)
	}
}

type result struct {
	reason string
	err    error
}

func TestFullSession(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	if m := testenv.Recv(t, tech); m.Type != protocol.TypeJoined {
		t.Fatalf("got %+v, want joined", m)
	}
	if got := <-screen.connected; got != "Alice Technician" {
		t.Fatalf("connected = %q", got)
	}
	// Pure SOVD discovery sequence: /version-info -> /components -> /faults -> /data/{item}.
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "v1", Method: "GET", Path: "/version-info"})
	if resp := testenv.Recv(t, tech); resp.Type != protocol.TypeResponse || resp.ID != "v1" || resp.Status != 200 || !strings.Contains(string(resp.Body), `"/sovd/v1"`) {
		t.Fatalf("version-info = %+v body %s", resp, resp.Body)
	}
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "c1", Method: "GET", Path: "/sovd/v1/components"})
	if resp := testenv.Recv(t, tech); resp.Type != protocol.TypeResponse || resp.ID != "c1" || resp.Status != 200 || !strings.Contains(string(resp.Body), `"engine"`) {
		t.Fatalf("components = %+v body %s", resp, resp.Body)
	}
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "f1", Method: "GET", Path: "/sovd/v1/components/engine/faults"})
	if resp := testenv.Recv(t, tech); resp.Type != protocol.TypeResponse || resp.ID != "f1" || resp.Status != 200 || !strings.Contains(string(resp.Body), `"P0301"`) {
		t.Fatalf("faults = %+v body %s", resp, resp.Body)
	}
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "r1", Method: "GET", Path: "/sovd/v1/components/battery/data/voltage"})
	resp := testenv.Recv(t, tech)
	if resp.Type != protocol.TypeResponse || resp.ID != "r1" || resp.Status != 200 || !strings.Contains(string(resp.Body), "12.4") {
		t.Fatalf("response = %+v body %s", resp, resp.Body)
	}
	owner <- car.ActionLeavePark
	if m := testenv.Recv(t, tech); m.Type != protocol.TypeEnded || m.Reason != protocol.ReasonNotParked {
		t.Fatalf("got %+v, want ended not_parked", m)
	}
	r := <-done
	if r.err != nil || r.reason != protocol.ReasonNotParked {
		t.Fatalf("RunSession = %q, %v", r.reason, r.err)
	}
	if got := <-screen.ended; got != protocol.ReasonNotParked {
		t.Fatalf("screen ended = %q", got)
	}
}

func TestOwnerEndsSession(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined
	<-screen.connected
	owner <- car.ActionEnd
	if m := testenv.Recv(t, tech); m.Type != protocol.TypeEnded || m.Reason != protocol.ReasonOwnerEnded {
		t.Fatalf("got %+v, want ended owner_ended", m)
	}
	if r := <-done; r.err != nil || r.reason != protocol.ReasonOwnerEnded {
		t.Fatalf("RunSession = %q, %v", r.reason, r.err)
	}
}

func TestCanStartRejectsNaNBattery(t *testing.T) {
	c := car.Car{Gear: "P", BatteryVolts: math.NaN()}
	if err := c.CanStart(); !errors.Is(err, car.ErrLowBattery) {
		t.Fatalf("err = %v, want ErrLowBattery", err)
	}
}

// A service that stops reading, as behind a dropped mobile link, must not delay the owner's screen.
func TestOwnerActionShowsEndedWhenServiceStopsReading(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		wsjson.Write(r.Context(), ws, protocol.Message{Type: protocol.TypeCode, Code: "123456", ExpiresAt: time.Now()})
		<-release
	}))
	defer srv.Close()
	defer close(release)

	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), "wss"+strings.TrimPrefix(srv.URL, "https"),
			srv.Client().Transport.(*http.Transport).TLSClientConfig,
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	<-screen.codes
	owner <- car.ActionLeavePark
	select {
	case got := <-screen.ended:
		if got != protocol.ReasonNotParked {
			t.Fatalf("screen ended = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("screen not updated within 1s")
	}
	release <- struct{}{}
	if r := <-done; r.err != nil || r.reason != protocol.ReasonNotParked {
		t.Fatalf("RunSession = %q, %v", r.reason, r.err)
	}
}

func TestCarStreamsSamplesAndStopsOnUnsubscribe(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeSubscribe, ID: "s1", Path: "/sovd/v1/components/battery/data/voltage", IntervalMS: 500})
	s1 := testenv.Recv(t, tech)
	if s1.Type != protocol.TypeSample || s1.ID != "s1" || s1.TS == "" || !strings.Contains(string(s1.Body), `"id":"voltage"`) {
		t.Fatalf("first sample = %+v body %s", s1, s1.Body)
	}
	s2 := testenv.Recv(t, tech)
	if s2.Type != protocol.TypeSample || s2.ID != "s1" {
		t.Fatalf("second sample = %+v", s2)
	}

	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeUnsubscribe, ID: "s1"})
	// Send a fence request so we know the car has processed the preceding unsubscribe,
	// then verify no further samples arrive for longer than the 500ms interval.
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "fence", Method: "GET", Path: "/sovd/v1/components/battery/data/voltage"})
	for {
		m := testenv.Recv(t, tech)
		if m.Type == protocol.TypeResponse && m.ID == "fence" {
			break
		}
	}
	testenv.ExpectSilence(t, tech, 700*time.Millisecond)
	if r := <-done; r.err != nil || r.reason != protocol.ReasonTechnicianLeft {
		t.Fatalf("RunSession = %q, %v", r.reason, r.err)
	}
}

func TestCarStreamUnknownItemReturns404(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeSubscribe, ID: "s1", Path: "/sovd/v1/components/battery/data/nope", IntervalMS: 500})
	resp := testenv.Recv(t, tech)
	if resp.Type != protocol.TypeResponse || resp.ID != "s1" || resp.Status != 404 {
		t.Fatalf("got %+v, want 404 response for s1", resp)
	}
	owner <- car.ActionEnd
	<-done
}

func TestCarLeaveParkStopsActiveStreams(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeSubscribe, ID: "s1", Path: "/sovd/v1/components/engine/data/o2_voltage", IntervalMS: 500})
	if m := testenv.Recv(t, tech); m.Type != protocol.TypeSample {
		t.Fatalf("got %+v, want sample", m)
	}
	owner <- car.ActionLeavePark
	for {
		m := testenv.Recv(t, tech)
		if m.Type == protocol.TypeEnded {
			if m.Reason != protocol.ReasonNotParked {
				t.Fatalf("ended = %q, want not_parked", m.Reason)
			}
			break
		}
	}
	if r := <-done; r.err != nil || r.reason != protocol.ReasonNotParked {
		t.Fatalf("RunSession = %q, %v", r.reason, r.err)
	}
}

func TestRapidUnsubscribeKeepsSessionAlive(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	for i := 0; i < 10; i++ {
		id := "s" + string(rune('a'+i))
		testenv.Send(t, tech, protocol.Message{Type: protocol.TypeSubscribe, ID: id, Path: "/sovd/v1/components/battery/data/voltage", IntervalMS: 500})
		testenv.Send(t, tech, protocol.Message{Type: protocol.TypeUnsubscribe, ID: id})
	}
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "r-alive", Method: "GET", Path: "/sovd/v1/components/battery/data/voltage"})
	for {
		m := testenv.Recv(t, tech)
		if m.Type == protocol.TypeSample {
			continue
		}
		if m.Type != protocol.TypeResponse || m.ID != "r-alive" || m.Status != 200 {
			t.Fatalf("got %+v, want 200 response for r-alive", m)
		}
		break
	}
	owner <- car.ActionEnd
	<-done
}

func TestCarLiveEngineStreamReflectsLiveMisfireToggle(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	engine := car.NewEngineSim()
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture(), Engine: engine}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeSubscribe, ID: "eng1", Path: "/sovd/v1/components/engine/data/live_engine", IntervalMS: 500})
	first := testenv.Recv(t, tech)
	if first.Type != protocol.TypeSample || !strings.Contains(string(first.Body), `"firing_order"`) {
		t.Fatalf("first live_engine sample = %+v body %s", first, first.Body)
	}
	// Toggle misfire live mid-session: disable cyl 1, enable cyl 3.
	if err := engine.SetMisfire(1, false); err != nil {
		t.Fatal(err)
	}
	if err := engine.SetMisfire(3, true); err != nil {
		t.Fatal(err)
	}
	var sawCyl3Misfire bool
	for i := 0; i < 6; i++ {
		m := testenv.Recv(t, tech)
		if m.Type != protocol.TypeSample {
			continue
		}
		var payload struct {
			Value car.EngineSnapshot `json:"value"`
		}
		if err := json.Unmarshal(m.Body, &payload); err == nil && payload.Value.Cylinders[2].Misfires > 0 {
			sawCyl3Misfire = true
			break
		}
	}
	if !sawCyl3Misfire {
		t.Fatal("never saw cylinder 3 misfire count increment after live SetMisfire(3, true)")
	}
	owner <- car.ActionEnd
	<-done
}

func TestCarScalarEngineGetAndStreamUseEngineSim(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	engine := car.NewEngineSim()
	engine.ClearMisfires()
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture(), Engine: engine}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	// Healthy engine: streamed short_term_fuel_trim must come from EngineSim (~0%), not fixture (+6.5%).
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeSubscribe, ID: "trim1", Path: "/sovd/v1/components/engine/data/short_term_fuel_trim", IntervalMS: 500})
	sample := testenv.Recv(t, tech)
	if sample.Type != protocol.TypeSample {
		t.Fatalf("got %+v, want sample", sample)
	}
	var body struct {
		Value float64 `json:"value"`
	}
	if err := json.Unmarshal(sample.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Value < -2.0 || body.Value > 2.0 {
		t.Fatalf("healthy streamed short_term_fuel_trim = %v, want [-2, 2] from EngineSim", body.Value)
	}
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeUnsubscribe, ID: "trim1"})

	// Toggle cyl 2 misfire and advance EngineSim; one-off GET must return live count > 0, not frozen 0.
	if err := engine.SetMisfire(2, true); err != nil {
		t.Fatal(err)
	}
	for engine.Current().Cylinders[1].Misfires == 0 {
		engine.Step()
	}
	wantCount := float64(engine.Current().Cylinders[1].Misfires)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "get-c2", Method: "GET", Path: "/sovd/v1/components/engine/data/cylinder_2_misfire_count"})
	for {
		m := testenv.Recv(t, tech)
		if m.Type == protocol.TypeSample {
			continue
		}
		if m.Type != protocol.TypeResponse || m.ID != "get-c2" || m.Status != 200 {
			t.Fatalf("got %+v, want 200 response for get-c2", m)
		}
		if err := json.Unmarshal(m.Body, &body); err != nil {
			t.Fatal(err)
		}
		if body.Value < wantCount {
			t.Fatalf("GET cylinder_2_misfire_count = %v, want >= %v", body.Value, wantCount)
		}
		break
	}
	owner <- car.ActionEnd
	<-done
}

func TestCarGetAdvancesWithoutAnyStream(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), env.CarURL, env.CarTLS(vin),
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	code := <-screen.codes
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	testenv.Recv(t, tech) // joined

	// With zero streams open, RunSession's single ticker still advances EngineSim.
	time.Sleep(1200 * time.Millisecond)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "get-c1", Method: "GET", Path: "/sovd/v1/components/engine/data/cylinder_1_misfire_count"})
	resp := testenv.Recv(t, tech)
	if resp.Type != protocol.TypeResponse || resp.ID != "get-c1" || resp.Status != 200 {
		t.Fatalf("got %+v, want 200 response", resp)
	}
	var body struct {
		Value float64 `json:"value"`
	}
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Value < 1 {
		t.Fatalf("GET cylinder_1_misfire_count without streams = %v, want >= 1", body.Value)
	}
	owner <- car.ActionEnd
	<-done
}

func TestCarEnforcesOwnStreamLimitsAndPathPrefix(t *testing.T) {
	got404 := make(chan int, 1)
	got429 := make(chan int, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		wsjson.Write(ctx, ws, protocol.Message{Type: protocol.TypeCode, Code: "123456", ExpiresAt: time.Now().Add(time.Minute)})
		// 1. Path missing /sovd/v1/components/ prefix must be rejected by the car itself.
		wsjson.Write(ctx, ws, protocol.Message{Type: protocol.TypeSubscribe, ID: "bad-prefix", Path: "battery/data/voltage", IntervalMS: 500})
		// 2. Six valid subscribes: 6th must be rejected with 429 by the car itself.
		for i := 1; i <= 6; i++ {
			wsjson.Write(ctx, ws, protocol.Message{Type: protocol.TypeSubscribe, ID: "c" + string(rune('0'+i)), Path: "/sovd/v1/components/battery/data/voltage", IntervalMS: 1})
		}
		for {
			var m protocol.Message
			if err := wsjson.Read(ctx, ws, &m); err != nil {
				return
			}
			if m.Type == protocol.TypeResponse && m.ID == "bad-prefix" {
				got404 <- m.Status
			}
			if m.Type == protocol.TypeResponse && m.ID == "c6" {
				got429 <- m.Status
				wsjson.Write(ctx, ws, protocol.Message{Type: protocol.TypeEnded, Reason: protocol.ReasonTechnicianLeft})
				return
			}
		}
	}))
	defer srv.Close()

	owner, screen := make(chan car.OwnerAction, 1), newScreen()
	done := make(chan result, 1)
	go func() {
		r, err := car.RunSession(context.Background(), "wss"+strings.TrimPrefix(srv.URL, "https"),
			srv.Client().Transport.(*http.Transport).TLSClientConfig,
			&car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
		done <- result{r, err}
	}()
	if st := <-got404; st != 404 {
		t.Fatalf("missing prefix status = %d, want 404", st)
	}
	if st := <-got429; st != 429 {
		t.Fatalf("6th stream status = %d, want 429", st)
	}
	if r := <-done; r.err != nil || r.reason != protocol.ReasonTechnicianLeft {
		t.Fatalf("RunSession = %q, %v", r.reason, r.err)
	}
}
