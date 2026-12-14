package car_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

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
	snap := testenv.Recv(t, tech)
	if snap.Type != protocol.TypeSnapshot || len(snap.Components) != 3 || snap.Components[0].Faults[0].Code != "P0301" {
		t.Fatalf("snapshot = %+v", snap)
	}
	if got := <-screen.connected; got != "Alice Technician" {
		t.Fatalf("connected = %q", got)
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
	testenv.Recv(t, tech) // snapshot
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
