package car

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bcesur/diag/internal/protocol"
)

var (
	ErrNotParked  = errors.New("car is not in park")
	ErrLowBattery = errors.New("battery voltage too low")
)

const MinBatteryVolts = 12.0

type Car struct {
	VIN          string
	Gear         string
	BatteryVolts float64
	Fixture      []FixtureComponent
}

// CanStart reports why the car may not open a remote session.
func (c *Car) CanStart() error {
	if c.Gear != "P" {
		return ErrNotParked
	}
	if !(c.BatteryVolts >= MinBatteryVolts) { // not <, so NaN fails
		return ErrLowBattery
	}
	return nil
}

// Screen is what the owner sees.
type Screen interface {
	ShowCode(code string, expires time.Time)
	ShowConnected(technician string)
	ShowEnded(reason string)
}

type OwnerAction int

const (
	ActionEnd OwnerAction = iota
	ActionLeavePark
)

// RunSession connects to the service and serves one session until it ends.
// It returns the ending reason, or an error if the car could not start or lost the connection.
func RunSession(ctx context.Context, url string, tlsCfg *tls.Config, c *Car, owner <-chan OwnerAction, screen Screen) (string, error) {
	if err := c.CanStart(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: tlsCfg}},
	})
	if err != nil {
		return "", err
	}
	defer ws.CloseNow()

	type read struct {
		m   protocol.Message
		err error
	}
	msgs := make(chan read)
	go func() {
		for {
			_, data, err := ws.Read(ctx)
			var m protocol.Message
			if err == nil {
				err = json.Unmarshal(data, &m)
			}
			select {
			case msgs <- read{m, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	handler := NewSOVDHandler(c.Fixture)
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case a := <-owner:
			reason := protocol.ReasonOwnerEnded
			if a == ActionLeavePark {
				reason = protocol.ReasonNotParked
			}
			if err := wsjson.Write(ctx, ws, protocol.Message{Type: protocol.TypeEnd, Reason: reason}); err != nil {
				return "", err
			}
			ws.Close(websocket.StatusNormalClosure, "")
			screen.ShowEnded(reason)
			return reason, nil
		case r := <-msgs:
			if r.err != nil {
				return "", r.err
			}
			var out *protocol.Message
			switch m := r.m; m.Type {
			case protocol.TypeCode:
				screen.ShowCode(m.Code, m.ExpiresAt)
			case protocol.TypeStarted:
				screen.ShowConnected(m.Technician)
			case protocol.TypeSnapshotRequest:
				out = &protocol.Message{Type: protocol.TypeSnapshot, Components: Snapshot(c.Fixture)}
			case protocol.TypeRequest:
				resp := Serve(handler, m)
				out = &resp
			case protocol.TypeEnded:
				screen.ShowEnded(m.Reason)
				return m.Reason, nil
			}
			if out != nil {
				if err := wsjson.Write(ctx, ws, *out); err != nil {
					return "", err
				}
			}
		}
	}
}
