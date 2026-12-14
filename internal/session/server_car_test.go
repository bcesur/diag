package session_test

import (
	"context"
	"crypto/tls"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bcesur/diag/internal/protocol"
	"github.com/bcesur/diag/internal/session"
	"github.com/bcesur/diag/internal/testenv"
)

const vin = "TSTCAR00000000001"

func TestCarWithoutCertificateIsRefused(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: env.CA.Pool()}}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, env.CarURL, &websocket.DialOptions{HTTPClient: client})
	if err == nil {
		c.CloseNow()
		t.Fatal("dial without a client certificate succeeded")
	}
}

func TestCarReceivesCode(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	m := testenv.Recv(t, env.DialCar(t, vin))
	if m.Type != protocol.TypeCode {
		t.Fatalf("Type = %q, want code", m.Type)
	}
	if !regexp.MustCompile(`^\d{6}$`).MatchString(m.Code) {
		t.Fatalf("Code = %q, want 6 digits", m.Code)
	}
	if d := m.ExpiresAt.Sub(time.Now().Add(10 * time.Minute)).Abs(); d > 5*time.Second {
		t.Fatalf("ExpiresAt = %v, %v away from now+10m", m.ExpiresAt, d)
	}
}

func TestCodeExpiryEndsCarConnection(t *testing.T) {
	cfg := session.DefaultConfig()
	cfg.CodeTTL = 100 * time.Millisecond
	env := testenv.Start(t, cfg)
	car := env.DialCar(t, vin)
	if m := testenv.Recv(t, car); m.Type != protocol.TypeCode {
		t.Fatalf("Type = %q, want code", m.Type)
	}
	if m := testenv.Recv(t, car); m.Type != protocol.TypeEnded || m.Reason != protocol.ReasonCodeExpired {
		t.Fatalf("got %q %q, want ended code_expired", m.Type, m.Reason)
	}
}

func TestSecondCarConnectionReplacesFirst(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	c1 := env.DialCar(t, vin)
	if m := testenv.Recv(t, c1); m.Type != protocol.TypeCode {
		t.Fatalf("c1 Type = %q, want code", m.Type)
	}
	c2 := env.DialCar(t, vin)
	if m := testenv.Recv(t, c2); m.Type != protocol.TypeCode {
		t.Fatalf("c2 Type = %q, want code", m.Type)
	}
	if m := testenv.Recv(t, c1); m.Type != protocol.TypeEnded || m.Reason != protocol.ReasonReplaced {
		t.Fatalf("c1 got %q %q, want ended replaced", m.Type, m.Reason)
	}
}

func TestWaitingCarEndLogsCarLeft(t *testing.T) {
	env := testenv.Start(t, session.DefaultConfig())
	car := env.DialCar(t, vin)
	if m := testenv.Recv(t, car); m.Type != protocol.TypeCode {
		t.Fatalf("Type = %q, want code", m.Type)
	}
	testenv.Send(t, car, protocol.Message{Type: protocol.TypeEnd, Reason: protocol.ReasonOwnerEnded})
	env.WaitLog(t, `"msg":"car_left"`)
}
