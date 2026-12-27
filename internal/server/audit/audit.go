// Package audit is rosdock's audit log (prompt 6.14): every action that changes something
// and everything rosdock does by itself, also when it was refused. Entries are stored as an
// event code with parameters, not as text, so that the UI shows each entry in the language
// of the reader (prompt 8). Viewing is not recorded.
//
// Parameters never hold a secret (prompt 5.11); the canary test (M-SEC-01) checks this.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Level of an entry, with the meaning of the log levels in prompt 6.16.
type Level string

// The levels.
const (
	Info  Level = "info"
	Warn  Level = "warn"
	Error Level = "error"
)

// Result of the recorded action.
type Result string

// The results.
const (
	OK       Result = "ok"
	Rejected Result = "rejected" // refused by rosdock, for example a wrong password
	Failed   Result = "failed"   // tried and failed
)

// Actors that are not a person (prompt 5.2).
const (
	ActorUser = "rosdock-user" // login with the password
	ActorBot  = "rosdock-bot"  // everything rosdock does by itself
)

// Event codes. The UI has a translation for each, with the parameters listed in Codes.
const (
	LoginSucceeded  = "auth.login.succeeded"
	LoginFailed     = "auth.login.failed"
	Locked          = "auth.locked"
	RateLimited     = "auth.rate_limited"
	Logout          = "auth.logout"
	SessionStarted  = "auth.session.started"
	Reconfirmed     = "auth.reconfirmed"
	ReconfirmFailed = "auth.reconfirm.failed"
	SessionsRevoked = "auth.sessions.revoked"
	Cleaned         = "audit.cleaned"

	// Stage A3: agents, their protocol, the repository, trust changes, machine tokens.
	AgentCreated         = "agent.created"
	AgentInvited         = "agent.invited"
	AgentEnrolled        = "agent.enrolled"
	AgentEnrollRefused   = "agent.enroll.refused"
	AgentRevoked         = "agent.revoked"
	AgentMuted           = "agent.muted"
	AgentUnmuted         = "agent.unmuted"
	AgentUnreachable     = "agent.unreachable"
	AgentReachable       = "agent.reachable"
	AgentClockSkew       = "agent.clock_skew"
	AgentWarningAck      = "agent.warning.acknowledged"
	ProtocolSenderBad    = "protocol.sender_mismatch"
	ProtocolSignatureBad = "protocol.signature_invalid"
	ProtocolReplay       = "protocol.replay"
	ProtocolRefused      = "protocol.refused"
	RepoAdopted          = "repo.remote.adopted"
	RepoProblem          = "repo.remote.problem"
	RepoCommitFailed     = "repo.commit.failed"
	ConfigInvalid        = "config.file_invalid"
	TrustPending         = "trust.change.pending"
	TrustAccepted        = "trust.change.accepted"
	TrustRejected        = "trust.change.rejected"
	TrustImported        = "trust.imported"
	TrustImportAck       = "trust.import.acknowledged"
	TokenCreated         = "token.created"
	TokenRevoked         = "token.revoked"
	TokenUsed            = "token.used"
	TokenRefused         = "token.refused"
	ContainerRevealed    = "container.revealed"

	// Stage A4.2: settings written by the UI (D-92, D-97, D-98).
	IPPlanChanged           = "settings.ip_plan.changed"
	GraphChanged            = "settings.graph.changed"
	IntegrationsChanged     = "settings.integrations.changed"
	NetworkColorChanged     = "network.color.changed"
	MachineChanged          = "machine.changed"
	MachineDeleted          = "machine.deleted"
	HostMachineChanged      = "agent.machine.changed"
	HostMachineCleared      = "agent.machine.cleared"
	HostAccessChanged       = "agent.access.changed"         // D-145
	HostIntegrationsChanged = "agent.integrations.changed"   // D-158
	DNSCheckChanged         = "settings.dns_check.changed"   // D-162
	DNSAlsoFromChanged      = "settings.dns_check.also_from" // D-186: the agents that look a name up too
	HostDNSCheckChanged     = "agent.dns_check.changed"      // D-162
	HostDNSAgentChanged     = "agent.dns_check.agent"        // D-171: the lookup by the agent of a host
	HostDNSServersChanged   = "agent.dns_check.servers"      // D-162: the DNS servers a host leaves out
	HostDNSNamesChanged     = "agent.dns_check.names"        // D-162: the target and the names of a host
	HostSiteChanged         = "agent.site.changed"
	HostSiteCleared         = "agent.site.cleared"

	// Stage A4.3.1: the route settings of a level (D-117).
	RoutesChanged = "settings.routes.changed"
	// ThresholdsChanged: the thresholds of the metrics of a level (D-174, step 6b).
	ThresholdsChanged = "settings.thresholds.changed"
	// WatchChanged: how long and for what the hosts watch after a deploy (B2.2, D-187).
	WatchChanged = "settings.watch.changed"
	// FindingHidden and FindingShown: a finding hidden on purpose in the file of an agent and
	// shown again (D-118).
	FindingHidden = "finding.hidden"
	FindingShown  = "finding.shown"

	// Stage A4.4: the allowed registries (D-75) and the update settings (D-129).
	RegistriesChanged = "settings.registries.changed"
	UpdatesChanged    = "settings.updates.changed"
	// ChangelogsChanged: the links to changelogs by image (D-77, the list in D-139).
	ChangelogsChanged = "settings.changelogs.changed"
	// UpdateCommandsChanged: the update commands of one's own (D-141).
	UpdateCommandsChanged = "settings.update_commands.changed"

	// Stage A5: an export of the UI, with its scope and whether it was anonymised (6.17, D-140).
	ExportCreated = "export.created"

	// Stage B3: the encryption of the repository (6.8, D-152). Keys stand there with their short
	// id only, files with their path.
	SecretsKeyCreated         = "secrets.key.created"
	SecretsKeyConfirmed       = "secrets.key.confirmed" // #nosec G101 -- the code of an event
	SecretsRecipientAdded     = "secrets.recipient.added"
	SecretsRecipientRemoved   = "secrets.recipient.removed"
	SecretsRecipientsPending  = "secrets.recipients.pending"
	SecretsRecipientsAccepted = "secrets.recipients.accepted"
	SecretsRecipientsRejected = "secrets.recipients.rejected"
	SecretsFilesEncrypted     = "secrets.files.encrypted"
	SecretsFilePlain          = "secrets.file.plain"
	SecretsConfigStray        = "secrets.config.stray" // #nosec G101 -- the code of an event

	// Stage B1: a stack taken over into the repository (6.4, D-161), with numbers of files and
	// of the values moved into the .env (D-163); never a content.
	StackAdopted = "stack.adopted"
	// StackSecretMoved: a password of a Compose file in the repository went into the .env (D-163).
	StackSecretMoved = "stack.secret.moved"
	// StackComposeFiles: files of a stack named as its Compose files in compose_files (D-169).
	StackComposeFiles = "stack.compose_files"
	// StackDeploy: a deploy was queued (B2.1), with the access it gained over the last deploy
	// of the stack on the host (D-176); StackDeployEnded: how it ended.
	StackDeploy      = "stack.deploy"
	StackDeployEnded = "stack.deploy_ended"
	// StackRemove: a remove of a stack was queued (B2.4, D-189), with whether it goes into the
	// archive and takes its volumes; StackRemoveEnded: how it ended. StackArchiveDeleted: an
	// entry of the archive deleted for good; StackArchiveSaved: files of an entry changed.
	StackRemove         = "stack.remove"
	StackRemoveEnded    = "stack.remove_ended"
	StackArchiveDeleted = "stack.archive.deleted"
	StackArchiveSaved   = "stack.archive.saved"
	// StackArchiveRestored: a file that an edit in the archive deleted, written back.
	StackArchiveRestored = "stack.archive.restored"
	// StackFilesSaved: files of a stack saved in the editor (B2.3, D-188), with the numbers and
	// the names of the files, never a content; StackFileRestored: a deleted file restored.
	StackFilesSaved   = "stack.files.saved"
	StackFileRestored = "stack.file.restored"
	// StackValueRefused: saving refused, as a value of the .env (by name, never the value) would
	// stand readable in a file; a warning, as trying values one by one could find one.
	StackValueRefused = "stack.files.value_refused"
	// StackCreated: a new stack made (6.6, D-189), with where its files came from (the stack of a
	// copy), how many values went into its .env, never a value, from how many files of a copy the
	// names moved into the .env went along, and whether settings left by a stack of the name went.
	StackCreated = "stack.created"
	// StackUnarchived: an entry of the archive restored as a stack (D-189), with its folder in the
	// archive, how many files and values, never a value, and whether its kept settings came along.
	StackUnarchived = "stack.unarchived"

	// Stage A6: the tasks (6.26, D-105, D-160), with id and title; the text never.
	TaskCreated  = "task.created"
	TaskChanged  = "task.changed"
	TaskDone     = "task.done"
	TaskReopened = "task.reopened"
	TaskDeleted  = "task.deleted"
)

// Codes lists every event code with the names of its parameters. Record refuses other codes
// and other parameters, and a test checks that the UI translates each code.
var Codes = map[string][]string{
	LoginSucceeded:  {"ip"},
	LoginFailed:     {"ip", "factor"},
	Locked:          {"ip", "minutes"},
	RateLimited:     {"attempts"},
	Logout:          {"ip"},
	SessionStarted:  {"ip"},
	Reconfirmed:     {"ip"},
	ReconfirmFailed: {"ip", "factor"},
	SessionsRevoked: {"count", "reason"},
	Cleaned:         {"count", "days"},

	AgentCreated:         {"site"},
	AgentInvited:         {"purpose", "expires"},
	AgentEnrolled:        {"key_id", "platform", "version", "ip", "invited_by"},
	AgentEnrollRefused:   {"ip", "count"},
	AgentRevoked:         {"key_id", "reason"},
	AgentMuted:           {"until"},
	AgentUnmuted:         {},
	AgentUnreachable:     {"since"},
	AgentReachable:       {"seconds"},
	AgentClockSkew:       {"seconds"},
	AgentWarningAck:      {"code"},
	ProtocolSenderBad:    {"claimed", "type"},
	ProtocolSignatureBad: {"ip", "count"},
	ProtocolReplay:       {"count"},
	ProtocolRefused:      {"ip", "count"},
	RepoAdopted:          {"from", "to", "files"},
	RepoProblem:          {"state"},
	RepoCommitFailed:     {"action"},
	ConfigInvalid:        {"path", "message"},
	TrustPending:         {"kind", "key_id"},
	TrustAccepted:        {"kind", "key_id"},
	TrustRejected:        {"kind", "key_id"},
	TrustImported:        {"count"},
	TrustImportAck:       {},
	TokenCreated:         {"name", "rights", "expires"},
	TokenRevoked:         {"name"},
	TokenUsed:            {"method", "path", "status", "ip"},
	TokenRefused:         {"ip", "count"},
	ContainerRevealed:    {"value", "code"}, // never the value itself (D-31)

	IPPlanChanged:           {"purposes"},
	GraphChanged:            {"collapse", "lines"},
	IntegrationsChanged:     {"sablier", "dnsweaver"},
	NetworkColorChanged:     {"network", "color", "scope"},
	MachineChanged:          {"machine", "site"},
	MachineDeleted:          {"machine"},
	HostMachineChanged:      {"machine"},
	HostMachineCleared:      {},
	HostAccessChanged:       {"ssh", "url", "command"},
	HostIntegrationsChanged: {"sablier", "dnsweaver"},
	DNSCheckChanged:         {"enabled", "minutes", "servers", "agents", "agent_findings"},
	DNSAlsoFromChanged:      {"name", "agents"},
	HostDNSCheckChanged:     {"dns_check"},
	HostDNSAgentChanged:     {"dns_agent"},
	HostDNSServersChanged:   {"skip"},
	HostDNSNamesChanged:     {"has_target", "target", "names"},
	HostSiteChanged:         {"site"},
	HostSiteCleared:         {},

	RoutesChanged:     {"scope", "site", "inbound", "outbound", "ranges", "proxies", "providers"},
	ThresholdsChanged: {"scope", "site", "minutes", "set", "off"},
	WatchChanged:      {"seconds", "warn", "error"},
	FindingHidden:     {"code", "kind", "object", "reason"},
	FindingShown:      {"code", "kind", "object"},

	RegistriesChanged:     {"added", "removed"},
	UpdatesChanged:        {"interval", "at", "pause", "stale", "platform"},
	ChangelogsChanged:     {"rules"},
	UpdateCommandsChanged: {"rules"},

	ExportCreated: {"scope", "hosts", "format", "anonymized", "stack_names", "pictures"},

	SecretsKeyCreated:         {"key_id"},
	SecretsKeyConfirmed:       {"key_id", "recipients"},
	SecretsRecipientAdded:     {"name", "key_id"},
	SecretsRecipientRemoved:   {"name", "key_id", "skipped"},
	SecretsRecipientsPending:  {"added", "removed"},
	SecretsRecipientsAccepted: {"added", "removed", "skipped"},
	SecretsRecipientsRejected: {"added", "removed", "skipped"},
	SecretsFilesEncrypted:     {"files"},
	SecretsFilePlain:          {"files"},
	SecretsConfigStray:        {"files"},

	StackAdopted:         {"stack", "files", "left_out", "ignored", "hidden", "plain", "moved", "compose_files"},
	StackSecretMoved:     {"stack", "file", "name"},
	StackComposeFiles:    {"stack", "files"},
	StackDeploy:          {"stack", "new", "gained", "start_stopped", "remove_orphans", "overwrite", "overwritten"},
	StackDeployEnded:     {"stack", "status", "code"},
	StackRemove:          {"stack", "archive", "volumes"},
	StackRemoveEnded:     {"stack", "status", "code", "archive"},
	StackArchiveDeleted:  {"stack", "folder"},
	StackArchiveSaved:    {"stack", "folder", "files", "deleted", "paths"},
	StackArchiveRestored: {"stack", "folder", "file"},
	StackFilesSaved:      {"stack", "files", "deleted", "hidden", "paths"},
	StackFileRestored:    {"stack", "file", "hidden"},
	StackValueRefused:    {"stack", "file", "name"},
	StackCreated:         {"stack", "source", "files", "values", "hidden", "left", "paths", "from", "moved"},
	StackUnarchived:      {"stack", "folder", "files", "values", "kept"},

	TaskCreated:  {"task", "title", "from"},
	TaskChanged:  {"task", "title", "what"},
	TaskDone:     {"task", "title", "next"},
	TaskReopened: {"task", "title"},
	TaskDeleted:  {"task", "title"},
}

// Reasons in the parameter "reason" of agent.revoked.
const (
	ReasonUI      = "ui"      // revoked in the UI
	ReasonAPI     = "api"     // replaced through the machine API
	ReasonRemote  = "remote"  // the key file was removed in the Git remote
	ReasonReplace = "replace" // revoked to be replaced
)

// Entry is one entry of the audit log. Empty strings mean "not applicable".
type Entry struct {
	ID        string            `json:"id"`
	Time      time.Time         `json:"time"`
	Level     Level             `json:"level"`
	Code      string            `json:"code"`
	Params    map[string]string `json:"params"`
	Agent     string            `json:"agent,omitempty"`
	Stack     string            `json:"stack,omitempty"`
	Container string            `json:"container,omitempty"`
	Actor     string            `json:"actor"`
	Reason    string            `json:"reason,omitempty"`
	Result    Result            `json:"result"`
	Commit    string            `json:"commit,omitempty"`
	Digests   string            `json:"digests,omitempty"`
	Job       string            `json:"job,omitempty"`
	// Trigger and Cause follow from the actor and the code (D-143); they are not stored.
	Trigger Trigger `json:"trigger"`
	Cause   string  `json:"cause,omitempty"`
}

// Log writes and reads the audit log.
type Log struct {
	db  *store.DB
	log *slog.Logger
	now func() time.Time

	mu        sync.Mutex
	listeners []func(Entry)
}

// New returns the audit log on db.
func New(db *store.DB, log *slog.Logger) *Log {
	return &Log{db: db, log: log, now: time.Now}
}

// Subscribe calls fn after every recorded entry, for the live updates of the UI. fn must
// not block.
func (l *Log) Subscribe(fn func(Entry)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listeners = append(l.listeners, fn)
}

// Record writes e and waits until it is stored. ID and time are set here.
func (l *Log) Record(ctx context.Context, e Entry) error {
	if err := validate(e); err != nil {
		return err
	}
	e.Time = l.now().UTC().Truncate(time.Millisecond)
	e.ID = ids.At(e.Time)
	e.label()
	if e.Params == nil {
		e.Params = map[string]string{}
	}
	params, err := json.Marshal(e.Params)
	if err != nil {
		return err
	}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO audit (id, time, level, code, params, agent, stack, container, actor, reason, result, commit_id, digests, job_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.ID, store.Time(e.Time), string(e.Level), e.Code, string(params), null(e.Agent), null(e.Stack), null(e.Container),
			e.Actor, null(e.Reason), string(e.Result), null(e.Commit), null(e.Digests), null(e.Job))
		return err
	})
	if err != nil {
		l.log.Error("cannot write the audit log; check the data directory and free disk space", logx.KeyArea, "audit", "code", e.Code, "err", err)
		return err
	}
	l.mu.Lock()
	listeners := slices.Clone(l.listeners)
	l.mu.Unlock()
	for _, fn := range listeners {
		fn(e)
	}
	return nil
}

func validate(e Entry) error {
	names, ok := Codes[e.Code]
	if !ok {
		return fmt.Errorf("audit: unknown event code %q", e.Code)
	}
	for k := range e.Params {
		if !slices.Contains(names, k) {
			return fmt.Errorf("audit: event %s has no parameter %q", e.Code, k)
		}
	}
	switch e.Level {
	case Info, Warn, Error:
	default:
		return fmt.Errorf("audit: invalid level %q", e.Level)
	}
	switch e.Result {
	case OK, Rejected, Failed:
	default:
		return fmt.Errorf("audit: invalid result %q", e.Result)
	}
	if e.Actor == "" {
		return errors.New("audit: no actor")
	}
	return nil
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// MaxLimit is the largest page of Query.
const MaxLimit = 200

// Filter selects entries. Zero values do not filter.
type Filter struct {
	From, To time.Time // From inclusive, To exclusive
	Levels   []Level
	Code     string // an event code, or a prefix ending in "." such as "auth."
	Actor    string
	Trigger  Trigger // "" for all
	Agent    string
	Stack    string
	Before   string // cursor: only entries older than this ID
	Limit    int    // 1 to MaxLimit; 0 means 50
}

var codeFilter = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)*\.?$`)

// ErrFilter is returned for an invalid filter.
var ErrFilter = errors.New("audit: invalid filter")

// Query returns the newest entries that match f, newest first, and the cursor of the next
// page ("" if there is none).
func (l *Log) Query(ctx context.Context, f Filter) ([]Entry, string, error) {
	limit := f.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 0 || limit > MaxLimit {
		return nil, "", ErrFilter
	}
	var where []string
	var args []any
	if !f.From.IsZero() {
		where, args = append(where, "time >= ?"), append(args, store.Time(f.From))
	}
	if !f.To.IsZero() {
		where, args = append(where, "time < ?"), append(args, store.Time(f.To))
	}
	if len(f.Levels) > 0 {
		var marks []string
		for _, lv := range f.Levels {
			if lv != Info && lv != Warn && lv != Error {
				return nil, "", ErrFilter
			}
			marks, args = append(marks, "?"), append(args, string(lv))
		}
		where = append(where, "level IN ("+strings.Join(marks, ",")+")")
	}
	if f.Code != "" {
		if !codeFilter.MatchString(f.Code) {
			return nil, "", ErrFilter
		}
		if strings.HasSuffix(f.Code, ".") {
			// The pattern above allows no % or _ wildcards besides _ in names; _ is escaped.
			where, args = append(where, `code LIKE ? ESCAPE '\'`), append(args, strings.ReplaceAll(f.Code, "_", `\_`)+"%")
		} else {
			where, args = append(where, "code = ?"), append(args, f.Code)
		}
	}
	for col, val := range map[string]string{"actor": f.Actor, "agent": f.Agent, "stack": f.Stack} {
		if val != "" {
			where, args = append(where, col+" = ?"), append(args, val)
		}
	}
	switch f.Trigger {
	case "":
	case TriggerAuto:
		where, args = append(where, "actor = ?"), append(args, ActorBot)
	case TriggerAPI:
		where, args = append(where, "substr(actor, 1, length(?)) = ?"), append(args, actorAPI, actorAPI)
	case TriggerPerson:
		where, args = append(where, "actor <> ? AND substr(actor, 1, length(?)) <> ?"), append(args, ActorBot, actorAPI, actorAPI)
	default:
		return nil, "", ErrFilter
	}
	if f.Before != "" {
		if !ids.Valid(f.Before) {
			return nil, "", ErrFilter
		}
		where, args = append(where, "id < ?"), append(args, f.Before)
	}
	q := `SELECT id, time, level, code, params, agent, stack, container, actor, reason, result, commit_id, digests, job_id FROM audit`
	if len(where) > 0 {
		// The conditions are fixed strings from above; every value is a parameter.
		q += " WHERE " + strings.Join(where, " AND ") // #nosec G202
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit+1)

	rows, err := l.db.Read().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var tm, level, params, result string
		var agent, stack, container, reason, commit, digests, job sql.NullString
		if err := rows.Scan(&e.ID, &tm, &level, &e.Code, &params, &agent, &stack, &container, &e.Actor, &reason,
			&result, &commit, &digests, &job); err != nil {
			return nil, "", err
		}
		if e.Time, err = store.ParseTime(tm); err != nil {
			return nil, "", err
		}
		if err := json.Unmarshal([]byte(params), &e.Params); err != nil {
			return nil, "", err
		}
		e.Level, e.Result = Level(level), Result(result)
		e.Agent, e.Stack, e.Container, e.Reason = agent.String, stack.String, container.String, reason.String
		e.Commit, e.Digests, e.Job = commit.String, digests.String, job.String
		e.label()
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

// CountErrors returns the number of entries with level error since t (prompt 6.14: the
// errors of the last 24 hours as a number in the navigation).
func (l *Log) CountErrors(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := l.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit WHERE level = 'error' AND time >= ?`, store.Time(since)).Scan(&n)
	return n, err
}

// Cleanup removes entries older than days (prompt 6.14, ROSDOCK_AUDIT_RETENTION_DAYS); 0
// keeps everything. A cleanup that removed entries is itself recorded.
func (l *Log) Cleanup(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	cutoff := store.Time(l.now().AddDate(0, 0, -days))
	var total int64
	for {
		var n int64
		err := l.db.Write(ctx, func(tx *sql.Tx) error {
			// In parts, so that other writes do not wait for one large delete.
			res, err := tx.Exec(`DELETE FROM audit WHERE id IN (SELECT id FROM audit WHERE time < ? LIMIT 5000)`, cutoff)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		if err != nil {
			// Ended with the server (shutdown during a cleanup): no error to report. On a slow
			// CI runner the start-up cleanup still ran at shutdown (seen in CI). Only the end
			// itself is quiet; a real error at the same moment, such as a full disk, is logged.
			if !ended(err) {
				l.log.Error("cannot clean up the audit log; check the data directory and free disk space", logx.KeyArea, "audit", "err", err)
			}
			return total, err
		}
		total += n
		if n < 5000 {
			break
		}
	}
	if total > 0 {
		l.log.Debug("audit log cleaned up", logx.KeyArea, "audit", "count", total, "days", days)
		return total, l.Record(ctx, Entry{
			Level: Info, Code: Cleaned, Actor: ActorBot, Result: OK,
			Params: map[string]string{"count": fmt.Sprint(total), "days": fmt.Sprint(days)},
		})
	}
	return 0, nil
}

// ended reports whether err only says that the server is shutting down: the context ended
// or the database is already closed.
func ended(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, store.ErrClosed)
}

// RunCleanup cleans up at once and then once a day until ctx ends (prompt 6.14).
func (l *Log) RunCleanup(ctx context.Context, days int) {
	if days <= 0 {
		return
	}
	_, _ = l.Cleanup(ctx, days)
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = l.Cleanup(ctx, days)
		}
	}
}

// Clone returns a copy of e with its own parameter map.
func (e Entry) Clone() Entry {
	e.Params = maps.Clone(e.Params)
	return e
}
