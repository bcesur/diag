package session

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bcesur/diag/internal/auth"
	"github.com/bcesur/diag/internal/protocol"
)

// TokenVerifier checks a technician's sign-in token.
type TokenVerifier interface {
	Verify(ctx context.Context, token string) (auth.Technician, error)
}

type Config struct {
	CodeTTL       time.Duration
	MaxWrongTries int
	Lockout       time.Duration
	JoinTimeout   time.Duration
	Verifier      TokenVerifier
	Log           *slog.Logger
}

func DefaultConfig() Config {
	return Config{CodeTTL: 10 * time.Minute, MaxWrongTries: 5, Lockout: 15 * time.Minute, JoinTimeout: 10 * time.Second}
}

// writeTimeout bounds every send, so a peer that stops reading can't hold a goroutine forever.
const writeTimeout = 5 * time.Second

// Server links cars and technicians by one-time code.
// shortcut: sessions held in memory, single instance; a shared store is needed to run more than one
type Server struct {
	cfg   Config
	log   *slog.Logger
	codes *CodeBook

	// mu covers cars and the carConn fields, and is held across Issue and Revoke so
	// that a VIN's valid code always belongs to s.cars[vin]. Never send while holding it.
	mu   sync.Mutex
	cars map[string]*carConn // vin -> current connection
}

// carConn is one car connection, waiting for a technician while expiry runs.
type carConn struct {
	vin    string
	ws     *websocket.Conn
	expiry *time.Timer // ends the connection with code_expired
}

func NewServer(cfg Config) *Server {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		cfg: cfg, log: log,
		codes: NewCodeBook(cfg.CodeTTL, cfg.MaxWrongTries, cfg.Lockout),
		cars:  map[string]*carConn{},
	}
}

// CarHandler is the WebSocket at /car. The car's VIN is its client certificate's Common Name.
func (s *Server) CarHandler() http.Handler {
	return http.HandlerFunc(s.serveCar)
}

func (s *Server) serveCar(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		http.Error(w, "client certificate required", http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has answered the request
	}
	c := &carConn{vin: r.TLS.PeerCertificates[0].Subject.CommonName, ws: ws}

	s.mu.Lock()
	old := s.cars[c.vin]
	s.cars[c.vin] = c
	code, expires := s.codes.Issue(c.vin)
	c.expiry = time.AfterFunc(s.cfg.CodeTTL, func() { s.expire(c) })
	s.mu.Unlock()

	if old != nil {
		go end(old.ws, protocol.ReasonReplaced) // its own read loop then cleans it up
	}
	send(ws, protocol.Message{Type: protocol.TypeCode, Code: code, ExpiresAt: expires})

	s.readCar(r.Context(), c)

	c.expiry.Stop()
	s.mu.Lock()
	if s.cars[c.vin] == c { // a replacement owns the VIN's newer code
		delete(s.cars, c.vin)
		s.codes.Revoke(c.vin)
	}
	s.mu.Unlock()
	s.log.Info("car_left", "vin", c.vin)
	ws.Close(websocket.StatusNormalClosure, "") // may wait ~5s for a car that has stopped reading
}

// readCar reads c until it closes. It reads the whole time, because the
// library notices a peer's close only during a read.
func (s *Server) readCar(ctx context.Context, c *carConn) {
	for {
		_, data, err := c.ws.Read(ctx) // not wsjson.Read: it closes the socket on bad JSON
		if err != nil {
			return
		}
		var m protocol.Message
		if err := json.Unmarshal(data, &m); err != nil {
			return
		}
		switch m.Type {
		case protocol.TypeEnd:
			return
		default: // a waiting car may send only end
			return
		}
	}
}

// expire ends c with code_expired if it is still waiting.
func (s *Server) expire(c *carConn) {
	s.mu.Lock()
	waiting := s.cars[c.vin] == c // Task 7: also require "not linked"; a fired timer can beat Stop()
	if waiting {
		delete(s.cars, c.vin)
		s.codes.Revoke(c.vin)
	}
	s.mu.Unlock()
	if waiting {
		end(c.ws, protocol.ReasonCodeExpired)
	}
}

// send writes m to ws. A failed send closes ws, which its read loop then notices.
func send(ws *websocket.Conn, m protocol.Message) {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	wsjson.Write(ctx, ws, m)
}

// end sends ended{reason} and closes ws. It blocks for the close handshake.
func end(ws *websocket.Conn, reason string) {
	send(ws, protocol.Message{Type: protocol.TypeEnded, Reason: reason})
	ws.Close(websocket.StatusNormalClosure, "")
}
