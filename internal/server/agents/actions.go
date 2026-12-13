package agents

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

// MaxMute is the longest mute; a longer silence is an agent that should be removed.
const MaxMute = 366 * 24 * time.Hour

// ErrMute is returned for an end of the mute in the past or too far ahead.
var ErrMute = errors.New("agents: invalid end of the mute")

// Revoke deletes the accepted key of an agent (prompt 5.3, M-PROTO-10): it takes effect at
// once, also for an open long poll; its invites end; the repository follows with one commit.
func (r *Registry) Revoke(ctx context.Context, name, actor, trigger, reason string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	if err := r.revoke(ctx, name, actor, reason); err != nil {
		return err
	}
	subject := r.o.Msgs.Must("commit.agent.revoked", map[string]string{"agent": name})
	if reason == audit.ReasonReplace {
		subject = r.o.Msgs.Must("commit.agent.revokedReplace", map[string]string{"agent": name})
	}
	_, err := r.mirror(ctx, name, "revoke-agent", actor, trigger, subject, "", nil)
	return err
}

// revoke changes the trust state only. It never commits: it is also called while the
// repository adopts a removal from the remote.
func (r *Registry) revoke(ctx context.Context, name, actor, reason string) error {
	now := r.o.Now()
	r.mu.Lock()
	a, ok := r.byName[name]
	if !ok {
		r.mu.Unlock()
		return ErrNotFound
	}
	var oldID protocol.KeyID
	hadKey := a.key != nil
	if hadKey {
		oldID = a.key.ID()
	}
	r.mu.Unlock()
	err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE agents SET key_id = NULL, public_key = NULL, revoked = ? WHERE name = ?`, store.Time(now), name); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE invites SET invalidated = ? WHERE agent = ? AND used IS NULL AND invalidated IS NULL`, store.Time(now), name); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE pending_trust_changes SET decided = ?, decided_by = ?, decision = 'superseded' WHERE scope = ? AND decided IS NULL`,
			store.Time(now), actor, name)
		return err
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	if hadKey {
		delete(r.byKey, oldID)
	}
	a.key, a.revoked = nil, now
	if a.waiter != nil {
		a.waiter.send(sigRevoked)
	}
	r.mu.Unlock()
	if hadKey {
		r.nonces.forget(oldID)
	}
	r.cancelJobs(ctx, name)
	keyID := ""
	if hadKey {
		keyID = oldID.String()
	}
	r.log.Warn("agent revoked; it needs a new invite to connect again", "agent", name, "reason", reason)
	r.changed(name)
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.AgentRevoked, Agent: name, Actor: actor, Result: audit.OK,
		Params: map[string]string{"key_id": keyID, "reason": reason}})
}

// Mute silences an agent until a time (prompt 6.23, D-49): one commit to
// <agent>/_rosdock.yml. The agent stays grey instead of red.
func (r *Registry) Mute(ctx context.Context, name string, m rosdockyml.Mute, actor, trigger string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	now := r.o.Now()
	if !m.Until.After(now) || m.Until.After(now.Add(MaxMute)) || len(m.Reason) > 500 || !utf8.ValidString(m.Reason) ||
		strings.ContainsAny(m.Reason, "\x00\r\n") {
		return ErrMute
	}
	if !r.exists(name) {
		return ErrNotFound
	}
	m.Until = m.Until.UTC().Truncate(time.Second)
	subject := r.o.Msgs.Must("commit.agent.muted", map[string]string{"agent": name, "until": m.Until.Format(time.RFC3339)})
	body := ""
	if m.Reason != "" {
		body = r.o.Msgs.Must("commit.reason", map[string]string{"reason": m.Reason})
	}
	_, err := r.mirror(ctx, name, "mute-agent", actor, trigger, subject, body, func(ctx context.Context, head *repo.Snapshot, e *repo.Edit) error {
		cur, err := head.ReadFile(ctx, rosdockyml.AgentPath(name))
		if errors.Is(err, repo.ErrNotFound) {
			cur, err = rosdockyml.NewAgentFile(name), nil
		}
		if err != nil {
			return err
		}
		next, err := rosdockyml.SetMute(cur, m)
		if err != nil {
			return err
		}
		if e.Write == nil {
			e.Write = map[string]repo.File{}
		}
		e.Write[rosdockyml.AgentPath(name)] = repo.File{Data: next}
		return nil
	})
	if err != nil {
		return err
	}
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentMuted, Agent: name, Actor: actor, Result: audit.OK, Reason: m.Reason,
		Params: map[string]string{"until": store.Time(m.Until)}})
}

// Unmute removes the mute of an agent.
func (r *Registry) Unmute(ctx context.Context, name, actor, trigger string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	if !r.exists(name) {
		return ErrNotFound
	}
	subject := r.o.Msgs.Must("commit.agent.unmuted", map[string]string{"agent": name})
	_, err := r.mirror(ctx, name, "unmute-agent", actor, trigger, subject, "", func(ctx context.Context, head *repo.Snapshot, e *repo.Edit) error {
		cur, err := head.ReadFile(ctx, rosdockyml.AgentPath(name))
		if errors.Is(err, repo.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		next, err := rosdockyml.ClearMute(cur)
		if err != nil {
			return err
		}
		if e.Write == nil {
			e.Write = map[string]repo.File{}
		}
		e.Write[rosdockyml.AgentPath(name)] = repo.File{Data: next}
		return nil
	})
	if err != nil {
		return err
	}
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentUnmuted, Agent: name, Actor: actor, Result: audit.OK,
		Params: map[string]string{}})
}

// AcknowledgeWarning removes the security warning of an agent after a person looked at it.
func (r *Registry) AcknowledgeWarning(ctx context.Context, name, actor string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	r.mu.Lock()
	a, ok := r.byName[name]
	code := ""
	if ok {
		code = a.warningCode
	}
	r.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	if code == "" {
		return nil
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET warning_code = NULL, warning_time = NULL WHERE name = ?`, name)
		return err
	}); err != nil {
		return err
	}
	r.mu.Lock()
	a.warningCode, a.warningTime = "", time.Time{}
	r.mu.Unlock()
	r.changed(name)
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentWarningAck, Agent: name, Actor: actor, Result: audit.OK,
		Params: map[string]string{"code": code}})
}

func (r *Registry) exists(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.byName[name]
	return ok
}
