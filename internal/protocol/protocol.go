// Package protocol defines the JSON message exchanged over every WebSocket.
package protocol

import (
	"encoding/json"
	"time"
)

// Message types.
const (
	TypeCode            = "code"
	TypeStarted         = "started"
	TypeSnapshotRequest = "snapshot_request"
	TypeSnapshot        = "snapshot"
	TypeJoin            = "join"
	TypeJoined          = "joined"
	TypeRequest         = "request"
	TypeResponse        = "response"
	TypeSubscribe       = "subscribe"
	TypeSample          = "sample"
	TypeUnsubscribe     = "unsubscribe"
	TypeEnd             = "end"
	TypeEnded           = "ended"
	TypeError           = "error"
)

// Reasons for end and ended.
const (
	ReasonOwnerEnded      = "owner_ended"
	ReasonNotParked       = "not_parked"
	ReasonTechnicianLeft  = "technician_left"
	ReasonCarDisconnected = "car_disconnected"
	ReasonCodeExpired     = "code_expired"
	ReasonReplaced        = "replaced"
)

// Error values for error messages.
const (
	ErrUnauthorized = "unauthorized"
	ErrInvalidCode  = "invalid_code"
	ErrLocked       = "locked"
	ErrBadMessage   = "bad_message"
)

type Message struct {
	Type       string          `json:"type"`
	Code       string          `json:"code,omitempty"`
	ExpiresAt  time.Time       `json:"expires_at,omitzero"`
	Technician string          `json:"technician,omitempty"`
	VIN        string          `json:"vin,omitempty"`
	Token      string          `json:"token,omitempty"`
	ID         string          `json:"id,omitempty"`
	Method     string          `json:"method,omitempty"`
	Path       string          `json:"path,omitempty"`
	IntervalMS int             `json:"interval_ms,omitempty"`
	TS         string          `json:"ts,omitempty"`
	Status     int             `json:"status,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
	Components []Component     `json:"components,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	Error      string          `json:"error,omitempty"`
}

type Component struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Version string  `json:"version"`
	Faults  []Fault `json:"faults"`
}

type Fault struct {
	Code        string `json:"code"`
	Description string `json:"description"`
	Status      string `json:"status"`
}
