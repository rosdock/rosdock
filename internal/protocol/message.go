package protocol

import (
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"time"
)

// ServerName is the name of the server in "from" and "to" (architecture 5.3). No agent may
// have this name.
const ServerName = "server"

// TimeFormat is the format of "ts" and of every time in a body: UTC, ISO 8601 with
// milliseconds and Z (prompt 8.1).
const TimeFormat = "2006-01-02T15:04:05.000Z"

// Time windows of architecture 5.4.
const (
	MaxClockSkew = 5 * time.Minute  // step 9
	NonceWindow  = 10 * time.Minute // step 10: twice the allowed skew
)

// NonceSize is the size of a nonce before encoding.
const NonceSize = 16

// Message is the decoded payload of an envelope (architecture 5.3).
type Message struct {
	Type    string
	From    string
	To      string
	Time    time.Time
	Nonce   string
	ReplyTo string
	Body    jsontext.Value // a JSON object, decoded with DecodeBody
}

type wireMessage struct {
	Type    string         `json:"type"`
	From    string         `json:"from"`
	To      string         `json:"to"`
	TS      string         `json:"ts"`
	Nonce   string         `json:"nonce"`
	ReplyTo string         `json:"reply_to"`
	Body    jsontext.Value `json:"body"`
}

// strict are the options of every decode: unknown members are refused. Duplicate names,
// invalid UTF-8 and data after the value are refused by encoding/json/v2 by default.
var strict = json.JoinOptions(json.RejectUnknownMembers(true))

var typePattern = regexp.MustCompile(`^[a-z]+(\.[a-z]+)*$`)

// NewNonce returns 16 random bytes as base64url.
func NewNonce() string {
	var b [NonceSize]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails (Go 1.24+)
	return b64.EncodeToString(b[:])
}

func validNonce(s string) bool {
	if len(s) != b64.EncodedLen(NonceSize) {
		return false
	}
	b, err := b64.DecodeString(s)
	return err == nil && len(b) == NonceSize
}

// FormatTime formats t as in TimeFormat.
func FormatTime(t time.Time) string {
	return t.UTC().Format(TimeFormat)
}

// ParseTime reads a time in exactly the form of TimeFormat.
func ParseTime(s string) (time.Time, error) {
	t, err := time.Parse(TimeFormat, s)
	if err != nil || FormatTime(t) != s {
		return time.Time{}, fmt.Errorf("%w: time not in the form %s", ErrPayload, TimeFormat)
	}
	return t, nil
}

// Encode builds the payload of a message with a new nonce. body must encode to a JSON
// object.
func Encode(typ, from, to string, now time.Time, replyTo string, body any) (payload []byte, nonce string, err error) {
	if !typePattern.MatchString(typ) {
		return nil, "", fmt.Errorf("protocol: invalid type %q", typ)
	}
	b, err := json.Marshal(body, json.Deterministic(true))
	if err != nil {
		return nil, "", err
	}
	if len(b) == 0 || b[0] != '{' {
		return nil, "", fmt.Errorf("protocol: body of %s is not an object", typ)
	}
	nonce = NewNonce()
	payload, err = json.Marshal(wireMessage{
		Type: typ, From: from, To: to, TS: FormatTime(now), Nonce: nonce, ReplyTo: replyTo, Body: b,
	}, json.Deterministic(true))
	return payload, nonce, err
}

// Decode reads a payload strictly (architecture 5.4, step 7): no unknown members, no
// duplicate names, no data after the value; the time, the nonce and the type in their
// fixed forms; the body an object.
func Decode(payload []byte) (*Message, error) {
	var w wireMessage
	if err := json.Unmarshal(payload, &w, strict); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPayload, err)
	}
	if len(w.Type) > 64 || !typePattern.MatchString(w.Type) {
		return nil, fmt.Errorf("%w: type", ErrPayload)
	}
	if len(w.From) > 253 || len(w.To) == 0 || len(w.To) > 253 {
		return nil, fmt.Errorf("%w: from or to", ErrPayload)
	}
	t, err := ParseTime(w.TS)
	if err != nil {
		return nil, err
	}
	if !validNonce(w.Nonce) {
		return nil, fmt.Errorf("%w: nonce", ErrPayload)
	}
	if w.ReplyTo != "" && !validNonce(w.ReplyTo) {
		return nil, fmt.Errorf("%w: reply_to", ErrPayload)
	}
	if w.Body.Kind() != '{' {
		return nil, fmt.Errorf("%w: body is not an object", ErrPayload)
	}
	return &Message{Type: w.Type, From: w.From, To: w.To, Time: t, Nonce: w.Nonce, ReplyTo: w.ReplyTo, Body: w.Body}, nil
}

// DecodeBody reads the body strictly into v, a pointer to the body type of m.Type.
func (m *Message) DecodeBody(v any) error {
	if err := json.Unmarshal(m.Body, v, strict); err != nil {
		return fmt.Errorf("%w: body of %s: %v", ErrPayload, m.Type, err)
	}
	return nil
}

// Skew returns how far the time of m lies from now; positive if the sender's clock is ahead.
func (m *Message) Skew(now time.Time) time.Duration {
	return m.Time.Sub(now)
}

// InTime reports whether the time of m lies within MaxClockSkew of now (step 9).
func (m *Message) InTime(now time.Time) bool {
	d := m.Skew(now)
	return d <= MaxClockSkew && d >= -MaxClockSkew
}
