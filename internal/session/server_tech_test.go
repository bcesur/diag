package session_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	simcar "github.com/bcesur/diag/internal/car"
	"github.com/bcesur/diag/internal/protocol"
	"github.com/bcesur/diag/internal/session"
	"github.com/bcesur/diag/internal/testenv"
)

const faultsPath = "/sovd/v1/components/engine/faults"

// expect receives the next message on c and fails unless it has type typ.
func expect(t *testing.T, c *websocket.Conn, typ string) protocol.Message {
	t.Helper()
	m := testenv.Recv(t, c)
	if m.Type != typ {
		t.Fatalf("got %+v, want type %q", m, typ)
	}
	return m
}

func expectEnded(t *testing.T, c *websocket.Conn, reason string) {
	t.Helper()
	if m := expect(t, c, protocol.TypeEnded); m.Reason != reason {
		t.Fatalf("ended reason = %q, want %q", m.Reason, reason)
	}
}

func expectError(t *testing.T, c *websocket.Conn, e string) {
	t.Helper()
	if m := expect(t, c, protocol.TypeError); m.Error != e {
		t.Fatalf("error = %q, want %q", m.Error, e)
	}
}

// dialCar connects car vin and returns it with its code.
func dialCar(t *testing.T, env *testenv.Env, vin string) (*websocket.Conn, string) {
	t.Helper()
	car := env.DialCar(t, vin)
	return car, expect(t, car, protocol.TypeCode).Code
}

// join dials a technician and sends join{token, code}.
func join(t *testing.T, env *testenv.Env, token, code string) *websocket.Conn {
	t.Helper()
	tech := env.DialTech(t)
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: token, Code: code})
	return tech
}

// startSession links a new car vin to a technician signed in with token, through the snapshot.
func startSession(t *testing.T, env *testenv.Env, vin, token string) (car, tech *websocket.Conn, code string) {
	t.Helper()
	car, code = dialCar(t, env, vin)
	tech = join(t, env, token, code)
	expect(t, car, protocol.TypeStarted)
	expect(t, car, protocol.TypeSnapshotRequest)
	testenv.Send(t, car, protocol.Message{Type: protocol.TypeSnapshot, Components: simcar.Snapshot(simcar.DefaultFixture())})
	expect(t, tech, protocol.TypeJoined)
	expect(t, tech, protocol.TypeSnapshot)
	return car, tech, code
}

// roundTrip relays one GET from tech to car and the car's answer back.
func roundTrip(t *testing.T, car, tech *websocket.Conn) {
	t.Helper()
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "r1", Method: "GET", Path: faultsPath})
	if m := expect(t, car, protocol.TypeRequest); m.ID != "r1" || m.Method != "GET" || m.Path != faultsPath {
		t.Fatalf("car got %+v, want r1 GET %s", m, faultsPath)
	}
	testenv.Send(t, car, protocol.Message{Type: protocol.TypeResponse, ID: "r1", Status: 200, Body: json.RawMessage(`{"items":[]}`)})
	if m := expect(t, tech, protocol.TypeResponse); m.ID != "r1" || m.Status != 200 || string(m.Body) != `{"items":[]}` {
		t.Fatalf("tech got %+v, want r1 200 {\"items\":[]}", m)
	}
}

func TestJoinStartsSessionWithSnapshot(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, code := dialCar(t, env, vin)
	tech := join(t, env, "alice-token", code)
	if m := expect(t, car, protocol.TypeStarted); m.Technician != "Alice Technician" {
		t.Fatalf("started technician = %q, want Alice Technician", m.Technician)
	}
	expect(t, car, protocol.TypeSnapshotRequest)
	testenv.Send(t, car, protocol.Message{Type: protocol.TypeSnapshot, Components: simcar.Snapshot(simcar.DefaultFixture())})
	if m := expect(t, tech, protocol.TypeJoined); m.VIN != vin {
		t.Fatalf("joined VIN = %q, want %q", m.VIN, vin)
	}
	if m := expect(t, tech, protocol.TypeSnapshot); len(m.Components) == 0 || m.Components[0].ID != "engine" {
		t.Fatalf("snapshot components = %+v, want engine first", m.Components)
	}
}

func TestBadTokenIsRejected(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, code := dialCar(t, env, vin)
	expectError(t, join(t, env, "nope", code), protocol.ErrUnauthorized)
	testenv.ExpectSilence(t, car, 200*time.Millisecond)
}

func TestCodeWorksOnce(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	_, _, code := startSession(t, env, vin, "alice-token")
	expectError(t, join(t, env, "bob-token", code), protocol.ErrInvalidCode)
}

func TestFiveWrongCodesLockTechnician(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	_, code := dialCar(t, env, vin)
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	for i := 0; i < 5; i++ {
		expectError(t, join(t, env, "alice-token", wrong), protocol.ErrInvalidCode)
	}
	expectError(t, join(t, env, "alice-token", code), protocol.ErrLocked)
}

func TestReplacedCodeIsRejected(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	_, code1 := dialCar(t, env, vin)
	_, code2 := dialCar(t, env, vin)
	expectError(t, join(t, env, "alice-token", code1), protocol.ErrInvalidCode)
	expect(t, join(t, env, "alice-token", code2), protocol.TypeJoined)
}

func TestWaitingCarLeavingRevokesCode(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, car *websocket.Conn){
		"end": func(t *testing.T, car *websocket.Conn) {
			testenv.Send(t, car, protocol.Message{Type: protocol.TypeEnd, Reason: protocol.ReasonOwnerEnded})
		},
		"close": func(t *testing.T, car *websocket.Conn) { car.CloseNow() },
	} {
		t.Run(name, func(t *testing.T) {
			env := testenv.Start(t, session.DefaultConfig())
			car, code := dialCar(t, env, vin)
			leave(t, car)
			env.WaitLog(t, `"msg":"car_left"`)
			expectError(t, join(t, env, "alice-token", code), protocol.ErrInvalidCode)
		})
	}
}

func TestReplacingLiveCarEndsBoth(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	dialCar(t, env, vin)
	expectEnded(t, car, protocol.ReasonReplaced)
	expectEnded(t, tech, protocol.ReasonReplaced)
}

func TestRelayRoundTrip(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	roundTrip(t, car, tech)
}

func TestDisallowedRequestNeverReachesCar(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeRequest, ID: "r2", Method: "POST", Path: faultsPath})
	if m := expect(t, tech, protocol.TypeResponse); m.ID != "r2" || m.Status != 403 {
		t.Fatalf("tech got %+v, want r2 403", m)
	}
	testenv.ExpectSilence(t, car, 200*time.Millisecond)
}

func TestRelayIsAudited(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	roundTrip(t, car, tech)
	want := []string{`"time":`, `"msg":"relay"`, `"technician":"Alice Technician"`, `"sub":"tech-1"`, `"vin":"TSTCAR00000000001"`, `"method":"GET"`, `"path":"` + faultsPath + `"`}
	for _, line := range strings.Split(env.Log.String(), "\n") {
		found := true
		for _, w := range want {
			found = found && strings.Contains(line, w)
		}
		if found {
			return
		}
	}
	t.Fatalf("no log line has all of %q:\n%s", want, env.Log.String())
}

func TestCarEndReachesTechnician(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	testenv.Send(t, car, protocol.Message{Type: protocol.TypeEnd, Reason: protocol.ReasonNotParked})
	expectEnded(t, tech, protocol.ReasonNotParked)
}

func TestCarEndWithUnknownReasonIsCarDisconnected(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	testenv.Send(t, car, protocol.Message{Type: protocol.TypeEnd, Reason: "bogus"})
	expectEnded(t, tech, protocol.ReasonCarDisconnected)
}

func TestTechnicianLeavingEndsCarSession(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	tech.Close(websocket.StatusNormalClosure, "")
	expectEnded(t, car, protocol.ReasonTechnicianLeft)
}

func TestCarDropEndsTechnicianSession(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, _ := startSession(t, env, vin, "alice-token")
	car.CloseNow()
	expectEnded(t, tech, protocol.ReasonCarDisconnected)
}

func TestMalformedMessageOnlyClosesThatConnection(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	carA, techA, _ := startSession(t, env, vin, "alice-token")
	carB, techB, _ := startSession(t, env, "TSTCAR00000000002", "bob-token")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := techA.Write(ctx, websocket.MessageText, []byte("not json")); err != nil {
		t.Fatal(err)
	}
	expectError(t, techA, protocol.ErrBadMessage)
	expectEnded(t, carA, protocol.ReasonTechnicianLeft)
	roundTrip(t, carB, techB)
}

func TestUnexpectedTypeIsBadMessage(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car, tech, code := startSession(t, env, vin, "alice-token")
	testenv.Send(t, tech, protocol.Message{Type: protocol.TypeJoin, Token: "alice-token", Code: code})
	expectError(t, tech, protocol.ErrBadMessage)
	expectEnded(t, car, protocol.ReasonTechnicianLeft)
}
