package car

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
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

// endTimeout bounds telling the service that the owner ended the session; writeTimeout bounds normal replies.
const (
	endTimeout   = 2 * time.Second
	writeTimeout = 5 * time.Second
)

type Car struct {
	VIN          string
	Gear         string
	BatteryVolts float64
	Fixture      []FixtureComponent
	Engine       *EngineSim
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

	engine := c.Engine
	if engine == nil {
		engine = NewEngineSim()
	}
	handler := NewSOVDHandlerWithEngine(c.Fixture, engine)
	streams := map[string]context.CancelFunc{}
	var liveEngineDrivers atomic.Int32
	stopAll := func() {
		for id, scancel := range streams {
			scancel()
			delete(streams, id)
		}
	}
	defer stopAll()

	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case a := <-owner:
			reason := protocol.ReasonOwnerEnded
			if a == ActionLeavePark {
				reason = protocol.ReasonNotParked
			}
			stopAll()
			screen.ShowEnded(reason) // the owner's action ends the session even if the service can't be told
			wctx, wcancel := context.WithTimeout(ctx, endTimeout)
			err := wsjson.Write(wctx, ws, protocol.Message{Type: protocol.TypeEnd, Reason: reason})
			wcancel()
			if err == nil {
				ws.Close(websocket.StatusNormalClosure, "")
			}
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
			case protocol.TypeSubscribe:
				item, ok := findDataItem(c.Fixture, m.Path)
				if !ok {
					out = &protocol.Message{Type: protocol.TypeResponse, ID: m.ID, Status: http.StatusNotFound, Body: json.RawMessage(`{"error":"not found"}`)}
					break
				}
				if prev, exists := streams[m.ID]; exists {
					prev()
				}
				interval := time.Duration(m.IntervalMS) * time.Millisecond
				if interval <= 0 {
					interval = time.Second
				}
				sctx, scancel := context.WithCancel(ctx)
				streams[m.ID] = scancel
				if item.ID == "live_engine" {
					liveEngineDrivers.Add(1)
				}
				go func(id string, it DataItem, d time.Duration) {
					if it.ID == "live_engine" {
						defer liveEngineDrivers.Add(-1)
					}
					streamItem(ctx, sctx, ws, id, it, d, engine, &liveEngineDrivers)
				}(m.ID, item, interval)
			case protocol.TypeUnsubscribe:
				if scancel, exists := streams[m.ID]; exists {
					scancel()
					delete(streams, m.ID)
				}
			case protocol.TypeEnded:
				stopAll()
				screen.ShowEnded(m.Reason)
				return m.Reason, nil
			}
			if out != nil {
				wctx, wcancel := context.WithTimeout(ctx, writeTimeout)
				err := wsjson.Write(wctx, ws, *out)
				wcancel()
				if err != nil {
					return "", err
				}
			}
		}
	}
}

func findDataItem(f []FixtureComponent, path string) (DataItem, bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/sovd/v1/components/"), "/")
	if len(parts) != 3 || parts[1] != "data" {
		return DataItem{}, false
	}
	for _, c := range f {
		if c.ID != parts[0] {
			continue
		}
		for _, d := range c.Data {
			if d.ID == parts[2] {
				return d, true
			}
		}
	}
	return DataItem{}, false
}

func streamItem(sessionCtx, streamCtx context.Context, ws *websocket.Conn, id string, item DataItem, interval time.Duration, engine *EngineSim, liveDrivers *atomic.Int32) {
	emit := func(tick int) bool {
		if streamCtx.Err() != nil {
			return false
		}
		var val any
		if item.ID == "live_engine" {
			val = engine.Step()
		} else if _, isEngineItem := engineItemValue(EngineSnapshot{}, item.ID); isEngineItem {
			// When live_engine is streaming, read its current snapshot to avoid multi-stepping EngineSim.
			var snap EngineSnapshot
			if liveDrivers.Load() > 0 {
				snap = engine.Current()
			} else {
				snap = engine.Step()
			}
			val, _ = engineItemValue(snap, item.ID)
		} else {
			val = LiveValue(item, tick)
		}
		body, _ := json.Marshal(map[string]any{"id": item.ID, "value": val, "unit": item.Unit})
		// Derive write timeout from sessionCtx (not streamCtx): cancelling a write context
		// in coder/websocket closes the underlying WebSocket connection.
		wctx, wcancel := context.WithTimeout(sessionCtx, writeTimeout)
		err := wsjson.Write(wctx, ws, protocol.Message{
			Type: protocol.TypeSample, ID: id, TS: time.Now().UTC().Format(time.RFC3339), Body: body,
		})
		wcancel()
		return err == nil
	}
	if !emit(0) {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for tick := 1; ; tick++ {
		select {
		case <-streamCtx.Done():
			return
		case <-ticker.C:
			if !emit(tick) {
				return
			}
		}
	}
}
