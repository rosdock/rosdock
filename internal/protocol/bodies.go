package protocol

import (
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"
)

// Message types of stage A3 (architecture 5.5). Every request has exactly one response
// type, or an Error.
const (
	TypeEnroll   = "enroll"
	TypeEnrollOK = "enroll.ok"
	TypePoll     = "poll"
	TypePollOK   = "poll.ok"
	TypeState    = "state"
	TypeStateOK  = "state.ok"
	TypeError    = "error"
)

// Compressible reports whether a message of type typ may carry a gzip-compressed payload.
// Only deliveries of state (and, from A5, metrics) may: a message with secrets must never be
// compressed, so that the length of its ciphertext reveals nothing about the secrets (D-21).
func Compressible(typ string) bool {
	return typ == TypeState
}

// Limits of strings in bodies. Docker values are cut by the agent before they are sent.
const (
	maxShortText = 256  // names, versions, platforms
	maxURL       = 2048 // a server address
)

// Enroll is the body of "enroll" (architecture 5.6). The message's "from" is empty: the
// agent learns its name from the answer.
type Enroll struct {
	InviteToken string `json:"invite_token"`
	PublicKey   string `json:"public_key"`
	Version     string `json:"version"`
	Platform    string `json:"platform"`
}

// Check checks the form of the fields.
func (e *Enroll) Check() error {
	if _, err := ParseInviteToken(e.InviteToken); err != nil {
		return err
	}
	if len(e.PublicKey) != KeyStringSize {
		return fmt.Errorf("%w: public_key", ErrPayload)
	}
	return checkTexts(map[string]string{"version": e.Version, "platform": e.Platform})
}

// EnrollOK is the body of "enroll.ok".
type EnrollOK struct {
	Agent              string `json:"agent"`
	KeyID              string `json:"key_id"`
	PollTimeoutSeconds int    `json:"poll_timeout_seconds"`
}

// StateRef names the state the agent has delivered last.
type StateRef struct {
	Epoch string `json:"epoch"`
	Seq   uint64 `json:"seq"`
}

// Poll is the body of "poll" (architecture 5.7). Job acknowledgements come with the jobs
// in stage A4.
type Poll struct {
	Version   string   `json:"version"`
	Platform  string   `json:"platform"`
	ServerURL string   `json:"server_url"` // the address in use (architecture 5.15)
	DockerOK  bool     `json:"docker_ok"`
	State     StateRef `json:"state"`
}

// Check checks the form of the fields.
func (p *Poll) Check() error {
	if p.State.Epoch != "" && !validEpoch(p.State.Epoch) {
		return fmt.Errorf("%w: state.epoch", ErrPayload)
	}
	if len(p.ServerURL) > maxURL || !printable(p.ServerURL) {
		return fmt.Errorf("%w: server_url", ErrPayload)
	}
	return checkTexts(map[string]string{"version": p.Version, "platform": p.Platform})
}

// PollOK is the body of "poll.ok". It comes at once when something is to do, otherwise
// after the poll timeout.
type PollOK struct {
	PollTimeoutSeconds int  `json:"poll_timeout_seconds"`
	ResyncState        bool `json:"resync_state"` // send a full state
}

// State modes (architecture 5.10).
const (
	StateFull  = "full"
	StateDelta = "delta"
)

// State is the body of "state". A full state carries Objects; a delta carries Upsert and
// applies only on top of BaseSeq of the same Epoch.
type State struct {
	Mode      string        `json:"mode"`
	Epoch     string        `json:"epoch"`
	Seq       uint64        `json:"seq"`
	BaseSeq   uint64        `json:"base_seq,omitzero"`
	Collected string        `json:"collected"`
	Objects   *StateObjects `json:"objects,omitzero"`
	Upsert    *StateObjects `json:"upsert,omitzero"`
}

// StateObjects are the objects of a state. Stage A3 delivers only the host; containers,
// networks, volumes, images, stacks and settings follow in stage A4.
type StateObjects struct {
	Host *Host `json:"host,omitzero"`
}

// Host is what Docker tells about the host (info and version).
type Host struct {
	Name            string `json:"name"`
	OperatingSystem string `json:"operating_system"`
	OSType          string `json:"os_type"`
	KernelVersion   string `json:"kernel_version"`
	Architecture    string `json:"architecture"`
	CPUs            int    `json:"cpus"`
	MemoryBytes     int64  `json:"memory_bytes"`
	DockerVersion   string `json:"docker_version"`
	APIVersion      string `json:"api_version"`
	SystemTime      string `json:"system_time"` // Docker's clock, RFC 3339 with offset (prompt 8.1)
}

// Check checks the form of a state delivery.
func (s *State) Check() error {
	if !validEpoch(s.Epoch) || s.Seq == 0 {
		return fmt.Errorf("%w: epoch or seq", ErrPayload)
	}
	if _, err := ParseTime(s.Collected); err != nil {
		return err
	}
	switch s.Mode {
	case StateFull:
		if s.Objects == nil || s.Upsert != nil || s.BaseSeq != 0 {
			return fmt.Errorf("%w: a full state has objects only", ErrPayload)
		}
		return s.Objects.check()
	case StateDelta:
		if s.Objects != nil || s.Upsert == nil || s.BaseSeq == 0 || s.BaseSeq >= s.Seq {
			return fmt.Errorf("%w: a delta has upsert and a base_seq below seq", ErrPayload)
		}
		return s.Upsert.check()
	}
	return fmt.Errorf("%w: mode", ErrPayload)
}

func (o *StateObjects) check() error {
	if o.Host == nil {
		return nil
	}
	h := o.Host
	if h.CPUs < 0 || h.CPUs > 1<<20 || h.MemoryBytes < 0 {
		return fmt.Errorf("%w: host numbers", ErrPayload)
	}
	return checkTexts(map[string]string{
		"name": h.Name, "operating_system": h.OperatingSystem, "os_type": h.OSType,
		"kernel_version": h.KernelVersion, "architecture": h.Architecture,
		"docker_version": h.DockerVersion, "api_version": h.APIVersion, "system_time": h.SystemTime,
	})
}

// StateOK is the body of "state.ok".
type StateOK struct {
	Resync bool `json:"resync"` // the delivery did not fit; send a full state
}

// Error is the body of "error": a code the receiver logs, with parameters, never a secret.
type Error struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitzero"`
}

// Error codes in an Error body.
const (
	CodeInviteInvalid  = "enroll.invite_invalid"    // unknown, used, expired or for another key
	CodeSenderMismatch = "protocol.sender_mismatch" // from does not match the key
	CodeClockSkew      = "protocol.clock_skew"      // params: server_time
	CodeReplay         = "protocol.replay"
	CodeType           = "protocol.type"
	CodeBodyInvalid    = "protocol.body_invalid"
	CodeRateLimited    = "protocol.rate_limited" // params: seconds
	CodeInternal       = "protocol.internal"
)

// epochs are 16 random bytes in base64url.
func validEpoch(s string) bool {
	return validNonce(s)
}

// NewEpoch returns a new epoch for full state deliveries.
func NewEpoch() string {
	return NewNonce()
}

var platformPattern = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+(/v[0-9]+)?$`)

// ValidPlatform reports whether s looks like linux/arm/v7.
func ValidPlatform(s string) bool {
	return len(s) <= 64 && platformPattern.MatchString(s)
}

func checkTexts(fields map[string]string) error {
	for name, v := range fields {
		if len(v) > maxShortText || !printable(v) {
			return fmt.Errorf("%w: %s", ErrPayload, name)
		}
	}
	return nil
}

// printable reports whether s is valid UTF-8 without control or invisible characters.
func printable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
