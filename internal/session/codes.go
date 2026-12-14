// Package session holds the in-memory state of remote diagnosis sessions.
package session

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// The texts equal the protocol error values sent to technicians.
var (
	ErrInvalidCode = errors.New("invalid_code")
	ErrLocked      = errors.New("locked")
)

type codeEntry struct {
	vin     string
	expires time.Time
}

// wrongTries counts a technician's wrong codes; the entry is forgotten after
// `until`, which is the end of the lockout once the limit is reached.
type wrongTries struct {
	n     int
	until time.Time
}

// CodeBook issues one-time codes per car and locks out technicians who guess wrong.
// shortcut: in memory, single instance; move to a shared store when the service runs on more than one instance
type CodeBook struct {
	ttl      time.Duration
	maxWrong int
	lockout  time.Duration
	now      func() time.Time

	mu    sync.Mutex
	codes map[string]codeEntry  // code -> entry
	byVIN map[string]string     // vin -> code
	wrong map[string]wrongTries // technician -> tries
}

func NewCodeBook(ttl time.Duration, maxWrong int, lockout time.Duration) *CodeBook {
	return &CodeBook{
		ttl: ttl, maxWrong: maxWrong, lockout: lockout, now: time.Now,
		codes: map[string]codeEntry{}, byVIN: map[string]string{}, wrong: map[string]wrongTries{},
	}
}

// sweep drops expired codes and forgotten technicians. Caller holds b.mu.
func (b *CodeBook) sweep(now time.Time) {
	for c, e := range b.codes {
		if now.After(e.expires) {
			delete(b.codes, c)
			delete(b.byVIN, e.vin)
		}
	}
	for t, w := range b.wrong {
		if now.After(w.until) {
			delete(b.wrong, t)
		}
	}
}

// Issue gives vin a fresh 6-digit code, replacing its earlier one.
func (b *CodeBook) Issue(vin string) (string, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.sweep(now)
	if old, ok := b.byVIN[vin]; ok {
		delete(b.codes, old)
	}
	var code string
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			panic(err) // crypto/rand failing is unrecoverable
		}
		code = fmt.Sprintf("%06d", n.Int64())
		if _, taken := b.codes[code]; !taken {
			break
		}
	}
	expires := now.Add(b.ttl)
	b.codes[code] = codeEntry{vin, expires}
	b.byVIN[vin] = code
	return code, expires
}

// Redeem consumes code for technician and returns the car's VIN.
func (b *CodeBook) Redeem(technician, code string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.sweep(now)
	w := b.wrong[technician]
	if w.n >= b.maxWrong {
		return "", ErrLocked
	}
	e, ok := b.codes[code]
	if !ok {
		w.n++
		w.until = now.Add(b.lockout)
		b.wrong[technician] = w
		return "", ErrInvalidCode
	}
	delete(b.codes, code)
	delete(b.byVIN, e.vin)
	delete(b.wrong, technician)
	return e.vin, nil
}

// Revoke invalidates vin's code, if any.
func (b *CodeBook) Revoke(vin string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.byVIN[vin]; ok {
		delete(b.codes, c)
		delete(b.byVIN, vin)
	}
}
