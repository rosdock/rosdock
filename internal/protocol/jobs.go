package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/redact"
)

// Job classes (architecture 5.8, D-4).
const (
	ClassQueued = "queued"
	ClassDirect = "direct"
)

// Job kinds. Stage A4 knows reveal; the others come with the stages that build them
// (adopt.*, dns.lookup, stack.deploy, stack.check).
const (
	KindReveal = "reveal"
)

// Statuses of a job result (architecture 5.12).
const (
	JobSucceeded   = "succeeded"
	JobFailed      = "failed"
	JobRejected    = "rejected"    // not run: expired, unknown kind, invalid parameters
	JobInterrupted = "interrupted" // was running when the agent stopped; never repeated (prompt 1.2)
)

// Limits and times of jobs.
const (
	DirectJobExpiry = 2 * time.Minute // D-82
	MaxJobParams    = 4 << 10         // params are small and never secret
	MaxJobResult    = 1 << 20         // job.result on the wire (architecture 5.16)
	MaxResultParams = 16
)

// Codes in a job result. Codes of later kinds come with them.
const (
	ResultExpired       = "job.expired"
	ResultKindUnknown   = "job.kind_unknown"
	ResultParamsInvalid = "job.params_invalid"
	ResultInterrupted   = "job.interrupted"
	ResultDocker        = "docker.unavailable"
	ResultNoContainer   = "container.not_found"
	ResultNoValue       = "reveal.not_found"
	ResultTooLarge      = "reveal.too_large"
)

// Job is a descriptor inside poll.ok (architecture 5.8).
type Job struct {
	ID      string         `json:"id"`
	Class   string         `json:"class"`
	Kind    string         `json:"kind"`
	Stack   string         `json:"stack,omitempty"`
	Params  jsontext.Value `json:"params"` // an object; decoded per kind with DecodeParams
	Created string         `json:"created"`
	Expires string         `json:"expires"`
}

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// Check checks the form of a descriptor.
func (j *Job) Check() error {
	if !ids.Valid(j.ID) || (j.Class != ClassQueued && j.Class != ClassDirect) ||
		len(j.Kind) > 64 || !codePattern.MatchString(j.Kind) {
		return fmt.Errorf("%w: job", ErrPayload)
	}
	if j.Stack != "" && names.Stack(j.Stack) != nil {
		return fmt.Errorf("%w: job.stack", ErrPayload)
	}
	if len(j.Params) > MaxJobParams || j.Params.Kind() != '{' {
		return fmt.Errorf("%w: job.params", ErrPayload)
	}
	created, err := ParseTime(j.Created)
	if err != nil {
		return err
	}
	expires, err := ParseTime(j.Expires)
	if err != nil {
		return err
	}
	if !expires.After(created) {
		return fmt.Errorf("%w: job.expires", ErrPayload)
	}
	return nil
}

// ExpiresAt returns the expiry of a checked job.
func (j *Job) ExpiresAt() time.Time {
	t, _ := ParseTime(j.Expires)
	return t
}

// DecodeParams reads the params strictly into v.
func (j *Job) DecodeParams(v any) error {
	if err := json.Unmarshal(j.Params, v, strict); err != nil {
		return fmt.Errorf("%w: params of %s: %v", ErrPayload, j.Kind, err)
	}
	return nil
}

// EncodeParams encodes params for a descriptor.
func EncodeParams(v any) (jsontext.Value, error) {
	b, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxJobParams {
		return nil, fmt.Errorf("protocol: params too large")
	}
	return b, nil
}

// Kinds of hidden values a reveal names (prompt 6.18).
const (
	ValueEnv         = "env"
	ValueLabel       = "label"
	ValueCmd         = "cmd"
	ValueEntrypoint  = "entrypoint"
	ValueHealthcheck = "healthcheck"
)

// RevealParams are the params of a reveal job: one value or all hidden values of one
// container (D-82). The agent reads the container again and checks its ID.
type RevealParams struct {
	Container string    `json:"container"`
	All       bool      `json:"all,omitzero"`
	Value     *ValueRef `json:"value,omitzero"`
}

// ValueRef names one value: an environment variable or a label by its name, an argument
// of the command, the entrypoint or the health check by its index.
type ValueRef struct {
	Kind  string `json:"kind"`
	Name  string `json:"name,omitempty"`
	Index int    `json:"index,omitzero"`
}

// Check checks the form of the params.
func (p *RevealParams) Check() error {
	if !ValidContainerID(p.Container) || p.All == (p.Value != nil) {
		return fmt.Errorf("%w: reveal", ErrPayload)
	}
	if p.Value == nil {
		return nil
	}
	return p.Value.Check()
}

// Check checks the form of a value reference.
func (v *ValueRef) Check() error {
	switch v.Kind {
	case ValueEnv, ValueLabel:
		if v.Name == "" || len(v.Name) > MaxLongText || !printableLong(v.Name) || v.Index != 0 {
			return fmt.Errorf("%w: value.name", ErrPayload)
		}
	case ValueCmd, ValueEntrypoint, ValueHealthcheck:
		if v.Name != "" || v.Index < 0 || v.Index >= MaxListItems {
			return fmt.Errorf("%w: value.index", ErrPayload)
		}
	default:
		return fmt.Errorf("%w: value.kind", ErrPayload)
	}
	return nil
}

// JobResult is the body of "job.result" (architecture 5.12). Data holds the result of the
// kind; for reveal the plaintext values, which the server never stores.
type JobResult struct {
	Job    string            `json:"job"`
	Status string            `json:"status"`
	Code   string            `json:"code,omitempty"`
	Params map[string]string `json:"params,omitzero"`
	Data   jsontext.Value    `json:"data,omitzero"`
}

// Check checks the form of a result.
func (r *JobResult) Check() error {
	if !ids.Valid(r.Job) {
		return fmt.Errorf("%w: job", ErrPayload)
	}
	switch r.Status {
	case JobSucceeded, JobFailed, JobRejected, JobInterrupted:
	default:
		return fmt.Errorf("%w: status", ErrPayload)
	}
	if r.Code != "" && (len(r.Code) > 64 || !codePattern.MatchString(r.Code)) {
		return fmt.Errorf("%w: code", ErrPayload)
	}
	if len(r.Params) > MaxResultParams {
		return fmt.Errorf("%w: params", ErrPayload)
	}
	for k, v := range r.Params {
		if len(k) > 64 || !codePattern.MatchString(k) || len(v) > MaxText || !printable(v) {
			return fmt.Errorf("%w: params", ErrPayload)
		}
	}
	// A failed job carries data only for kinds that say what went wrong in it (stack.deploy);
	// the server checks that per kind.
	if len(r.Data) > 0 && ((r.Status != JobSucceeded && r.Status != JobFailed) || r.Data.Kind() != '{') {
		return fmt.Errorf("%w: data", ErrPayload)
	}
	return nil
}

// DecodeData reads the data strictly into v.
func (r *JobResult) DecodeData(v any) error {
	if err := json.Unmarshal(r.Data, v, strict); err != nil {
		return fmt.Errorf("%w: data: %v", ErrPayload, err)
	}
	return nil
}

// JobResultOK is the body of "job.result.ok".
type JobResultOK struct{}

// RevealData is the data of a succeeded reveal: the plaintext of the values asked for.
type RevealData struct {
	Values []RevealedValue `json:"values"`
}

// RevealedValue is one plaintext value. For an argument it is the whole element.
type RevealedValue struct {
	Kind  string `json:"kind"`
	Name  string `json:"name,omitempty"`
	Index int    `json:"index,omitzero"`
	Value string `json:"value"`
}

// Check checks the form of the data: valid references, values valid UTF-8.
func (d *RevealData) Check() error {
	if len(d.Values) > 4*MaxListItems {
		return fmt.Errorf("%w: values", ErrPayload)
	}
	for _, v := range d.Values {
		ref := ValueRef{Kind: v.Kind, Name: v.Name, Index: v.Index}
		if err := ref.Check(); err != nil {
			return err
		}
		if !utf8.ValidString(v.Value) {
			return fmt.Errorf("%w: value", ErrPayload)
		}
	}
	return nil
}

// Settings are the settings the server gives every agent in poll.ok (D-80). The agent
// waits for them before it delivers its first state, so that its own patterns apply from
// the start.
type Settings struct {
	Version                  string   `json:"version"` // changes with every other field
	CollectIntervalSeconds   int      `json:"collect_interval_seconds"`
	DiskUsageIntervalSeconds int      `json:"disk_usage_interval_seconds"`
	RedactPatterns           []string `json:"redact_patterns,omitzero"` // additions to the built-in patterns
	// The metrics (6.22, D-126, D-174): how often the agent measures, and how many hours it
	// keeps in its buffer while the server does not take them. Both zero: a server without
	// metrics, the agent does not measure.
	MetricsIntervalSeconds int `json:"metrics_interval_seconds,omitzero"`
	MetricsBufferHours     int `json:"metrics_buffer_hours,omitzero"`
}

// Bounds of the intervals, also for the variables of the server.
const (
	MinCollectInterval   = 5
	MaxCollectInterval   = 3600
	MinDiskUsageInterval = 60
	MaxDiskUsageInterval = 7 * 24 * 3600
)

// WithVersion returns s with Version derived from the other fields.
func (s Settings) WithVersion() Settings {
	s.Version = ""
	b, _ := json.Marshal(s, json.Deterministic(true))
	sum := sha256.Sum256(b)
	s.Version = hex.EncodeToString(sum[:8])
	return s
}

var settingsVersion = regexp.MustCompile(`^[0-9a-f]{16}$`)

func validSettingsVersion(s string) bool { return settingsVersion.MatchString(s) }

// Check checks the form of the settings.
func (s *Settings) Check() error {
	if !validSettingsVersion(s.Version) ||
		s.CollectIntervalSeconds < MinCollectInterval || s.CollectIntervalSeconds > MaxCollectInterval ||
		s.DiskUsageIntervalSeconds < MinDiskUsageInterval || s.DiskUsageIntervalSeconds > MaxDiskUsageInterval {
		return fmt.Errorf("%w: settings", ErrPayload)
	}
	if !s.MetricsOff() && (s.MetricsIntervalSeconds < MinMetricsInterval || s.MetricsIntervalSeconds > MaxMetricsInterval ||
		s.MetricsBufferHours < 1 || s.MetricsBufferHours > MaxMetricsBufferHours) {
		return fmt.Errorf("%w: settings.metrics", ErrPayload)
	}
	if _, err := redact.New(s.RedactPatterns); err != nil {
		return fmt.Errorf("%w: settings.redact_patterns", ErrPayload)
	}
	return nil
}

// MetricsOff reports that the settings ask for no metrics: a server before the metrics.
func (s *Settings) MetricsOff() bool {
	return s.MetricsIntervalSeconds == 0 && s.MetricsBufferHours == 0
}
