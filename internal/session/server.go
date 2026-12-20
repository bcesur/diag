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
const (
	writeTimeout            = 5 * time.Second
	minStreamIntervalMS     = 500
	maxStreamIntervalMS     = 60000
	defaultStreamIntervalMS = 1000
	maxActiveStreams        = 5
	sampleQueueSize         = 16
)

// Server links cars and technicians by one-time code.
// shortcut: sessions held in memory, single instance; a shared store is needed to run more than one
type Server struct {
	cfg   Config
	log   *slog.Logger
	codes *CodeBook

	// mu covers cars and the carConn fields, and is held across Issue, Redeem and Revoke
	// so that a VIN's valid code always belongs to s.cars[vin]. Never send while holding it.
	// Whoever removes a car from cars under mu owns that ending: it alone notifies both sides.
	mu   sync.Mutex
	cars map[string]*carConn // vin -> current connection, waiting or linked
}

// carConn is one car connection: waiting for a technician while expiry runs, then linked.
type carConn struct {
	vin             string
	ws              *websocket.Conn
	expiry          *time.Timer     // ends the connection with code_expired
	tech            *websocket.Conn // the linked technician; nil while waiting, never changed once set
	techName        string
	techSub         string
	samples         chan protocol.Message
	sampleStop      chan struct{}
	stopSamplesOnce sync.Once
	subs            map[string]string // active stream id -> path, guarded by s.mu
}

func (c *carConn) stopSamples() {
	c.stopSamplesOnce.Do(func() {
		if c.sampleStop != nil {
			close(c.sampleStop)
		}
	})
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
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.PeerCertificates[0].Subject.CommonName == "" {
		http.Error(w, "client certificate with a VIN required", http.StatusUnauthorized)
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

	if old != nil { // its own read loop then cleans it up
		go end(old.ws, protocol.ReasonReplaced)
		s.endTech(old, protocol.ReasonReplaced)
	}
	send(ws, protocol.Message{Type: protocol.TypeCode, Code: code, ExpiresAt: expires})

	reason := s.readCar(r.Context(), c)

	c.expiry.Stop()
	s.mu.Lock()
	mine := s.cars[c.vin] == c // else expiry, a replacement or the technician's side ended it
	if mine {
		delete(s.cars, c.vin)
		s.codes.Revoke(c.vin)
	}
	s.mu.Unlock()
	if mine {
		s.endTech(c, reason)
	}
	s.log.Info("car_left", "vin", c.vin)
	ws.Close(websocket.StatusNormalClosure, "") // may wait ~5s for a car that has stopped reading
}

// readCar reads c until it closes, forwarding a linked car's snapshot and responses to
// its technician. It reads the whole time, because the library notices a peer's close
// only during a read. It returns the reason to give the technician.
func (s *Server) readCar(ctx context.Context, c *carConn) string {
	// shortcut: no WebSocket ping, so a silently dropped mobile connection is noticed only by TCP keepalive (minutes); add a ping loop before running over real networks
	for {
		m, err := readMsg(ctx, c.ws)
		if err != nil {
			return protocol.ReasonCarDisconnected
		}
		s.mu.Lock()
		tech := c.tech
		s.mu.Unlock()
		switch {
		case m.Type == protocol.TypeEnd:
			if m.Reason != protocol.ReasonOwnerEnded && m.Reason != protocol.ReasonNotParked {
				return protocol.ReasonCarDisconnected
			}
			return m.Reason
		case tech != nil && (m.Type == protocol.TypeSnapshot || m.Type == protocol.TypeResponse):
			if m.Type == protocol.TypeResponse && m.Status >= 400 && m.ID != "" {
				s.mu.Lock()
				delete(c.subs, m.ID)
				s.mu.Unlock()
			}
			send(tech, m)
		case tech != nil && m.Type == protocol.TypeSample:
			select {
			case c.samples <- protocol.Message{Type: protocol.TypeSample, ID: m.ID, TS: m.TS, Body: m.Body}:
			default: // slow technician drops stale samples so control frames never stall
			}
		default: // a waiting car may send only end; bad JSON has no type
			return protocol.ReasonCarDisconnected
		}
	}
}

// writeSamples drains c.samples to c.tech until the session ends.
func (s *Server) writeSamples(c *carConn) {
	for {
		select {
		case <-c.sampleStop:
			return
		default:
		}
		select {
		case <-c.sampleStop:
			return
		case m := <-c.samples:
			send(c.tech, m)
		}
	}
}

// endTech ends c's session, if linked, by sending its technician ended{reason}.
// Call it only after removing c from s.cars under s.mu: that makes the caller the
// ending's owner and freezes c.tech, since link only sets it on a current car.
func (s *Server) endTech(c *carConn, reason string) {
	if c.tech == nil {
		return
	}
	c.stopSamples()
	s.log.Info("session_ended", "vin", c.vin, "technician", c.techName, "sub", c.techSub, "reason", reason)
	go end(c.tech, reason)
}

// TechHandler is the WebSocket at /tech. The technician's first message must be join.
func (s *Server) TechHandler() http.Handler {
	return http.HandlerFunc(s.serveTech)
}

func (s *Server) serveTech(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil) // keeps the default same-origin check
	if err != nil {
		return // Accept has answered the request
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	ctx := r.Context()

	jctx, cancel := context.WithTimeout(ctx, s.cfg.JoinTimeout)
	m, err := readMsg(jctx, ws)
	if err != nil {
		cancel()
		return // no join in time, or the technician left
	}
	c, tech, fail := s.link(jctx, ws, m)
	cancel()
	name := tech.Name
	if fail != "" {
		s.log.Info("join_failed", "technician", name, "sub", tech.Subject, "error", fail)
		send(ws, protocol.Message{Type: protocol.TypeError, Error: fail})
		return
	}
	// joined goes out before snapshot_request, so the snapshot can't overtake it.
	defer c.stopSamples()
	send(c.ws, protocol.Message{Type: protocol.TypeStarted, Technician: name})
	send(ws, protocol.Message{Type: protocol.TypeJoined, VIN: c.vin, Technician: name})
	send(c.ws, protocol.Message{Type: protocol.TypeSnapshotRequest})

	rctx := ctx
	if !tech.ExpiresAt.IsZero() {
		var rcancel context.CancelFunc
		rctx, rcancel = context.WithDeadline(ctx, tech.ExpiresAt)
		defer rcancel()
	}
	s.relay(rctx, ws, c, tech)

	s.mu.Lock()
	mine := s.cars[c.vin] == c // else the car's side or a replacement ended it
	if mine {
		delete(s.cars, c.vin)
	}
	s.mu.Unlock()
	if mine {
		s.log.Info("session_ended", "vin", c.vin, "technician", name, "sub", tech.Subject, "reason", protocol.ReasonTechnicianLeft)
		go end(c.ws, protocol.ReasonTechnicianLeft)
	}
}

// link verifies m's token, redeems its code and links ws to that car. On failure it
// returns the protocol error to send, with the technician if known.
func (s *Server) link(ctx context.Context, ws *websocket.Conn, m protocol.Message) (*carConn, auth.Technician, string) {
	if m.Type != protocol.TypeJoin {
		return nil, auth.Technician{}, protocol.ErrBadMessage
	}
	tech, err := s.cfg.Verifier.Verify(ctx, m.Token)
	if err != nil {
		return nil, auth.Technician{}, protocol.ErrUnauthorized
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	vin, err := s.codes.Redeem(tech.Subject, m.Code)
	if err != nil {
		return nil, tech, err.Error() // the texts equal the protocol error values
	}
	c := s.cars[vin] // a valid code always belongs to s.cars[vin], which is waiting
	c.expiry.Stop()
	c.tech, c.techName, c.techSub = ws, tech.Name, tech.Subject
	c.samples = make(chan protocol.Message, sampleQueueSize)
	c.sampleStop = make(chan struct{})
	c.subs = map[string]string{}
	go s.writeSamples(c)
	s.log.Info("session_started", "vin", vin, "technician", tech.Name, "sub", tech.Subject) // under mu, so it precedes session_ended
	return c, tech, ""
}

// relay forwards the technician's allowed requests and stream subscriptions to c
// until the technician leaves or sends an unexpected message type.
func (s *Server) relay(ctx context.Context, ws *websocket.Conn, c *carConn, tech auth.Technician) {
	// shortcut: no WebSocket ping, so a silently dropped mobile connection is noticed only by TCP keepalive (minutes); add a ping loop before running over real networks
	for {
		m, err := readMsg(ctx, ws)
		if err != nil {
			return
		}
		switch m.Type {
		case protocol.TypeRequest:
			if !Allowed(m.Method, m.Path) {
				s.log.Info("relay_denied", "technician", tech.Name, "sub", tech.Subject, "vin", c.vin, "method", m.Method, "path", m.Path)
				send(ws, protocol.Message{Type: protocol.TypeResponse, ID: m.ID, Status: http.StatusForbidden, Body: json.RawMessage(`{"error":"not allowed"}`)})
				continue
			}
			s.log.Info("relay", "technician", tech.Name, "sub", tech.Subject, "vin", c.vin, "method", m.Method, "path", m.Path)
			send(c.ws, protocol.Message{Type: protocol.TypeRequest, ID: m.ID, Method: m.Method, Path: m.Path})
		case protocol.TypeSubscribe:
			if !AllowedDataItem(m.Path) {
				s.log.Info("stream_denied", "technician", tech.Name, "sub", tech.Subject, "vin", c.vin, "path", m.Path)
				send(ws, protocol.Message{Type: protocol.TypeResponse, ID: m.ID, Status: http.StatusForbidden, Body: json.RawMessage(`{"error":"not allowed"}`)})
				continue
			}
			interval := m.IntervalMS
			if interval == 0 {
				interval = defaultStreamIntervalMS
			}
			s.mu.Lock()
			dup := c.subs[m.ID] != ""
			full := len(c.subs) >= maxActiveStreams
			if m.ID != "" && !dup && !full && interval >= minStreamIntervalMS && interval <= maxStreamIntervalMS {
				c.subs[m.ID] = m.Path
			}
			s.mu.Unlock()
			if m.ID == "" || dup || interval < minStreamIntervalMS || interval > maxStreamIntervalMS {
				send(ws, protocol.Message{Type: protocol.TypeResponse, ID: m.ID, Status: http.StatusBadRequest, Body: json.RawMessage(`{"error":"invalid subscribe"}`)})
				continue
			}
			if full {
				send(ws, protocol.Message{Type: protocol.TypeResponse, ID: m.ID, Status: http.StatusTooManyRequests, Body: json.RawMessage(`{"error":"too many streams"}`)})
				continue
			}
			s.log.Info("stream_started", "technician", tech.Name, "sub", tech.Subject, "vin", c.vin, "id", m.ID, "path", m.Path, "interval_ms", interval)
			send(c.ws, protocol.Message{Type: protocol.TypeSubscribe, ID: m.ID, Path: m.Path, IntervalMS: interval})
		case protocol.TypeUnsubscribe:
			s.mu.Lock()
			path, ok := c.subs[m.ID]
			if ok {
				delete(c.subs, m.ID)
			}
			s.mu.Unlock()
			if ok {
				s.log.Info("stream_stopped", "technician", tech.Name, "sub", tech.Subject, "vin", c.vin, "id", m.ID, "path", path)
				send(c.ws, protocol.Message{Type: protocol.TypeUnsubscribe, ID: m.ID})
			}
		default:
			send(ws, protocol.Message{Type: protocol.TypeError, Error: protocol.ErrBadMessage})
			return
		}
	}
}

// readMsg returns the next message on ws. Bad JSON gives a message with no type.
func readMsg(ctx context.Context, ws *websocket.Conn) (protocol.Message, error) {
	_, data, err := ws.Read(ctx) // not wsjson.Read: it closes the socket on bad JSON
	var m protocol.Message
	if err == nil && json.Unmarshal(data, &m) != nil {
		m = protocol.Message{}
	}
	return m, err
}

// expire ends c with code_expired if it is still waiting.
func (s *Server) expire(c *carConn) {
	s.mu.Lock()
	waiting := s.cars[c.vin] == c && c.tech == nil // a fired timer can beat Stop() in link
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
