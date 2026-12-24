package protocol

import (
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/ids"
)

// Message types (architecture 5.5). Every request has exactly one response type, or an
// Error.
const (
	TypeEnroll      = "enroll"
	TypeEnrollOK    = "enroll.ok"
	TypePoll        = "poll"
	TypePollOK      = "poll.ok"
	TypeState       = "state"
	TypeStateOK     = "state.ok"
	TypeMetrics     = "metrics"
	TypeMetricsOK   = "metrics.ok"
	TypeJobResult   = "job.result"
	TypeJobResultOK = "job.result.ok"
	TypeError       = "error"
)

// Compressible reports whether a message of type typ may carry a gzip-compressed payload.
// Only deliveries of state and of metrics may: a message with secrets must never be
// compressed, so that the length of its ciphertext reveals nothing about the secrets (D-21).
func Compressible(typ string) bool {
	return typ == TypeState || typ == TypeMetrics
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

// StateRef names the state the agent has delivered last. Read is when the agent last read
// Docker and found that state still true; the agent sends only changes, so without it the
// server would show the time of the last change as the age of the data.
type StateRef struct {
	Epoch string `json:"epoch"`
	Seq   uint64 `json:"seq"`
	Read  string `json:"read,omitempty"`
}

// Poll is the body of "poll" (architecture 5.7).
type Poll struct {
	Version   string   `json:"version"`
	Platform  string   `json:"platform"`
	ServerURL string   `json:"server_url"` // the address in use (architecture 5.15)
	DockerOK  bool     `json:"docker_ok"`
	State     StateRef `json:"state"`
	Acks      []string `json:"acks,omitzero"`      // jobs received since the last poll (5.8)
	Settings  string   `json:"settings,omitempty"` // version of the settings in effect; empty until the first
	// Metrics says that the agent measures and takes the metrics settings (D-174). Both sides
	// refuse unknown members and the server is never older than its agents: so the server
	// sends the metrics settings only to an agent that says so, never to an older one.
	Metrics bool `json:"metrics,omitzero"`
	// Deploy says whether the agent can deploy: its stacks directory is there and writable
	// (D-184). An agent before B2 sends nothing and gets no stack.deploy or stack.check.
	Deploy string `json:"deploy,omitempty"`
	// Watch says that the agent watches the services after a deploy (D-102, D-187): only then
	// does the server send it the settings of watching in the payload.
	Watch bool `json:"watch,omitzero"`
}

// MaxAcks bounds the acknowledgements in one poll.
const MaxAcks = 64

// Check checks the form of the fields.
func (p *Poll) Check() error {
	if p.State.Epoch != "" && !validEpoch(p.State.Epoch) {
		return fmt.Errorf("%w: state.epoch", ErrPayload)
	}
	if p.State.Read != "" {
		if _, err := ParseTime(p.State.Read); err != nil || p.State.Epoch == "" {
			return fmt.Errorf("%w: state.read", ErrPayload)
		}
	}
	if len(p.ServerURL) > maxURL || !printable(p.ServerURL) {
		return fmt.Errorf("%w: server_url", ErrPayload)
	}
	if len(p.Acks) > MaxAcks {
		return fmt.Errorf("%w: acks", ErrPayload)
	}
	for _, id := range p.Acks {
		if !ids.Valid(id) {
			return fmt.Errorf("%w: acks", ErrPayload)
		}
	}
	if p.Settings != "" && !validSettingsVersion(p.Settings) {
		return fmt.Errorf("%w: settings", ErrPayload)
	}
	if !ValidDeploy(p.Deploy) {
		return fmt.Errorf("%w: deploy", ErrPayload)
	}
	return checkTexts(map[string]string{"version": p.Version, "platform": p.Platform})
}

// PollOK is the body of "poll.ok". It comes at once when something is to do, otherwise
// after the poll timeout.
type PollOK struct {
	PollTimeoutSeconds int       `json:"poll_timeout_seconds"`
	ResyncState        bool      `json:"resync_state"` // send a full state
	Jobs               []Job     `json:"jobs,omitzero"`
	Settings           *Settings `json:"settings,omitzero"` // the settings in effect, in every answer
	// MetricsBackfill is how many deliveries of buffered metrics the agent may send per
	// minute (architecture 5.11); the current values always go. Zero: DefaultMetricsBackfill.
	// Only for an agent that polls with metrics: true.
	MetricsBackfill int `json:"metrics_backfill,omitzero"`
}

// MaxJobsPerPoll bounds the jobs in one poll.ok.
const MaxJobsPerPoll = 16

// Check checks the form of the fields. A job of a kind the agent does not know is not an
// error here: the agent answers it with "rejected".
func (p *PollOK) Check() error {
	if p.PollTimeoutSeconds < 0 || len(p.Jobs) > MaxJobsPerPoll || p.MetricsBackfill < 0 || p.MetricsBackfill > MaxMetricsBackfill {
		return fmt.Errorf("%w: poll.ok", ErrPayload)
	}
	for i := range p.Jobs {
		if err := p.Jobs[i].Check(); err != nil {
			return err
		}
	}
	if p.Settings != nil {
		return p.Settings.Check()
	}
	return nil
}

// State modes (architecture 5.10).
const (
	StateFull  = "full"
	StateDelta = "delta"
)

// State is the body of "state". A full state carries Objects; a delta carries Upsert and
// Delete and applies only on top of BaseSeq of the same Epoch.
type State struct {
	Mode      string        `json:"mode"`
	Epoch     string        `json:"epoch"`
	Seq       uint64        `json:"seq"`
	BaseSeq   uint64        `json:"base_seq,omitzero"`
	Collected string        `json:"collected"`
	Objects   *StateObjects `json:"objects,omitzero"`
	Upsert    *StateObjects `json:"upsert,omitzero"`
	Delete    *StateDelete  `json:"delete,omitzero"`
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
		if s.Objects == nil || s.Upsert != nil || s.Delete != nil || s.BaseSeq != 0 {
			return fmt.Errorf("%w: a full state has objects only", ErrPayload)
		}
		return s.Objects.check()
	case StateDelta:
		if s.Objects != nil || (s.Upsert == nil && s.Delete == nil) || s.BaseSeq == 0 || s.BaseSeq >= s.Seq {
			return fmt.Errorf("%w: a delta has upsert or delete and a base_seq below seq", ErrPayload)
		}
		if s.Upsert != nil {
			if err := s.Upsert.check(); err != nil {
				return err
			}
		}
		if s.Delete != nil {
			return s.Delete.check()
		}
		return nil
	}
	return fmt.Errorf("%w: mode", ErrPayload)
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
	// CodeMetricsInvalid refuses a delivery of metrics whose records do not pass Check: the
	// agent passes them over, as sending them again cannot change that. Every other refusal
	// leaves them in its buffer.
	CodeMetricsInvalid = "metrics.invalid"
	CodeRateLimited    = "protocol.rate_limited" // params: seconds
	CodeInternal       = "protocol.internal"
	CodeJobUnknown     = "job.unknown"  // not a job delivered to this agent
	CodeJobFinished    = "job.finished" // the job has a result already, or expired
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
