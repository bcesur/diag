// Package testenv runs the session service over real TLS for tests.
package testenv

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bcesur/diag/internal/auth"
	"github.com/bcesur/diag/internal/devpki"
	"github.com/bcesur/diag/internal/protocol"
	"github.com/bcesur/diag/internal/session"
)

// SafeBuffer is a bytes.Buffer that the server's goroutines and the test can share.
type SafeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *SafeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *SafeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type fakeVerifier map[string]auth.Technician

func (f fakeVerifier) Verify(_ context.Context, token string) (auth.Technician, error) {
	if t, ok := f[token]; ok {
		return t, nil
	}
	return auth.Technician{}, errors.New("unknown token")
}

// FakeVerifier accepts only "alice-token" and "bob-token".
var FakeVerifier session.TokenVerifier = fakeVerifier{
	"alice-token": {Subject: "tech-1", Name: "Alice Technician"},
	"bob-token":   {Subject: "tech-2", Name: "Bob Technician"},
}

type Env struct {
	CarURL  string
	TechURL string
	CA      *devpki.CA
	Log     *SafeBuffer
}

// Start serves a session.Server's car side over mTLS and its technician side over plain TLS.
// cfg.Log is replaced by a JSON logger into Env.Log, and a nil cfg.Verifier by FakeVerifier.
func Start(t *testing.T, cfg session.Config) *Env {
	t.Helper()
	ca, err := devpki.NewCA("test CA")
	if err != nil {
		t.Fatal(err)
	}
	serverCert, err := ca.IssueServer("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	env := &Env{CA: ca, Log: &SafeBuffer{}}
	cfg.Log = slog.New(slog.NewJSONHandler(env.Log, nil))
	if cfg.Verifier == nil {
		cfg.Verifier = FakeVerifier
	}
	s := session.NewServer(cfg)

	mux := http.NewServeMux()
	mux.Handle("/car", s.CarHandler())
	srv := httptest.NewUnstartedServer(mux)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    ca.Pool(),
	}
	srv.Config.ErrorLog = log.New(env.Log, "", 0) // TLS handshake errors go to Env.Log, not test output
	srv.StartTLS()
	t.Cleanup(srv.Close)
	env.CarURL = "wss" + strings.TrimPrefix(srv.URL, "https") + "/car"

	techMux := http.NewServeMux()
	techMux.Handle("/tech", s.TechHandler())
	techSrv := httptest.NewUnstartedServer(techMux)
	techSrv.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	techSrv.Config.ErrorLog = log.New(env.Log, "", 0)
	techSrv.StartTLS()
	t.Cleanup(techSrv.Close)
	env.TechURL = "wss" + strings.TrimPrefix(techSrv.URL, "https") + "/tech"
	return env
}

// CarTLS returns a client config for the car vin: a certificate whose Common Name is vin, and the test CA as root.
func (e *Env) CarTLS(vin string) *tls.Config {
	cert, err := e.CA.IssueClient(vin)
	if err != nil {
		panic(err)
	}
	return &tls.Config{RootCAs: e.CA.Pool(), Certificates: []tls.Certificate{cert}}
}

// DialCar connects as the car vin, presenting a client certificate whose Common Name is vin.
func (e *Env) DialCar(t *testing.T, vin string) *websocket.Conn {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: e.CarTLS(vin)}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, e.CarURL, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

// DialTech connects to the technician side, trusting the test CA.
func (e *Env) DialTech(t *testing.T) *websocket.Conn {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: e.CA.Pool()}}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, e.TechURL, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func Send(t *testing.T, c *websocket.Conn, m protocol.Message) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, c, m); err != nil {
		t.Fatalf("send %s: %v", m.Type, err)
	}
}

// Recv returns the next message, failing after 2s.
func Recv(t *testing.T, c *websocket.Conn) protocol.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("recv: %v", err)
	}
	var m protocol.Message
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("recv %q: %v", data, err)
	}
	return m
}

// ExpectSilence fails if a message arrives within d. The timed-out read closes c, so call it last.
func ExpectSilence(t *testing.T, c *websocket.Conn, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if _, data, err := c.Read(ctx); err == nil {
		t.Fatalf("got %s, want silence for %v", data, d)
	}
}

// WaitLog fails unless substr appears in the server log within 2s.
func (e *Env) WaitLog(t *testing.T, substr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(e.Log.String(), substr) {
		if time.Now().After(deadline) {
			t.Fatalf("log has no %q after 2s:\n%s", substr, e.Log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
