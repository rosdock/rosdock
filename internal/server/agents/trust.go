package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

// KindAgentKey is the kind of a pending change of an agent key.
const KindAgentKey = "agent_key"

// kvImported marks that the trust state was taken over from the repository once (R-16).
const kvImported = "trust.imported"

// agentOfKeyPath returns the agent of _agents/<agent>.pub. Reserved names (the server's host
// name and `server`, D-55) are no agents: a key file for one of them is never taken over and
// never becomes a pending change (review A3, separate review).
func (r *Registry) agentOfKeyPath(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "_agents/")
	if !ok {
		return "", false
	}
	name, ok := strings.CutSuffix(rest, ".pub")
	if !ok || names.Agent(name) != nil {
		return "", false
	}
	if r.CheckName(name) != nil {
		r.log.Warn("a key file in the repository uses a reserved name; it is ignored", "path", p)
		return "", false
	}
	return name, true
}

func parseKeyFile(b []byte) (*protocol.PublicKey, error) {
	return protocol.ParsePublicKey(strings.TrimSuffix(string(b), "\n"))
}

// OnRemote checks changes from the Git remote before the repository adopts them
// (architecture 6.3, D-2, M-REPO-04): a removed agent key is revoked at once; a new or
// changed one waits for a person. On the first content of a remote, with no agent known yet,
// the keys are taken over once (recovery, R-16).
//
// It runs in the repository's worker and must not commit.
func (r *Registry) OnRemote(ctx context.Context, u repo.Update) error {
	if u.From == "" && r.empty() {
		return r.importKeys(ctx, u)
	}
	now := r.o.Now()
	for _, d := range u.Changes {
		name, ok := r.agentOfKeyPath(d.Path)
		if !ok {
			continue
		}
		r.mu.Lock()
		a := r.byName[name]
		var accepted *protocol.PublicKey
		if a != nil {
			accepted = a.key
		}
		r.mu.Unlock()
		if d.Status == repo.Deleted {
			if accepted != nil {
				r.log.Warn("the key of an agent was removed in the Git remote; the agent is revoked", "agent", name, "commit", u.To.Commit)
				if err := r.revoke(ctx, name, audit.ActorBot, audit.ReasonRemote); err != nil {
					return err
				}
			}
			continue
		}
		b, err := u.To.ReadFile(ctx, d.Path)
		if err != nil {
			r.log.Warn("a key file from the Git remote cannot be read; it is ignored", "path", d.Path, "err", err)
			continue
		}
		key, err := parseKeyFile(b)
		if err != nil {
			r.log.Warn("a key file from the Git remote is not a rosdock key; it is ignored", "path", d.Path)
			continue
		}
		if accepted != nil && accepted.Equal(key) {
			continue // the state rosdock has, for example its own push coming back
		}
		if err := r.addPending(ctx, name, accepted, key, u.To.Commit, now); err != nil {
			return err
		}
	}
	return nil
}

func (r *Registry) empty() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.byName) == 0
}

func (r *Registry) addPending(ctx context.Context, name string, accepted, key *protocol.PublicKey, commit string, now time.Time) error {
	old := ""
	if accepted != nil {
		old = accepted.ID().String()
	}
	err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE pending_trust_changes SET decided = ?, decided_by = ?, decision = 'superseded'
			WHERE scope = ? AND decided IS NULL`, store.Time(now), audit.ActorBot, name); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO pending_trust_changes (id, kind, scope, old, new, commit_id, detected) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			newID(), KindAgentKey, name, nullStr(old), key.String(), commit, store.Time(now))
		return err
	})
	if err != nil {
		return err
	}
	r.log.Warn("a changed agent key came from the Git remote; it takes effect only after it is accepted in the UI", "agent", name, "commit", commit)
	r.changed(name)
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.TrustPending, Agent: name, Actor: audit.ActorBot, Result: audit.Rejected,
		Commit: commit, Params: map[string]string{"kind": KindAgentKey, "key_id": key.ID().String()}})
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// importKeys accepts every agent key of the first content of a remote while rosdock knows no
// agent yet: a recovery from the repository (architecture 6.3). The UI warns until someone
// acknowledges it (R-16).
func (r *Registry) importKeys(ctx context.Context, u repo.Update) error {
	now := r.o.Now()
	type found struct {
		name string
		key  *protocol.PublicKey
	}
	var all []found
	seen := map[protocol.KeyID]bool{}
	for _, d := range u.Changes {
		name, ok := r.agentOfKeyPath(d.Path)
		if !ok || d.Status == repo.Deleted {
			continue
		}
		b, err := u.To.ReadFile(ctx, d.Path)
		if err != nil {
			continue
		}
		key, err := parseKeyFile(b)
		if err != nil || seen[key.ID()] {
			r.log.Warn("a key file of the repository is not a valid, unique rosdock key; it is not taken over", "path", d.Path)
			continue
		}
		seen[key.ID()] = true
		all = append(all, found{name, key})
	}
	if len(all) == 0 {
		return nil
	}
	err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, f := range all {
			if _, err := tx.Exec(`INSERT INTO agents (name, created, created_by, key_id, public_key, enrolled) VALUES (?, ?, ?, ?, ?, ?)`,
				f.name, store.Time(now), audit.ActorBot, f.key.ID().String(), f.key.String(), store.Time(now)); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, kvImported, store.Time(now))
		return err
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	for _, f := range all {
		a := &agent{name: f.name, created: now, createdBy: audit.ActorBot, key: f.key, enrolled: now, reach: Never, reachSince: now}
		r.byName[f.name] = a
		r.byKey[f.key.ID()] = a
	}
	r.mu.Unlock()
	r.log.Warn("the agent keys of the repository were taken over, because rosdock had no agents yet; check _agents/ in the repository", "count", len(all))
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.TrustImported, Actor: audit.ActorBot, Result: audit.OK, Commit: u.To.Commit,
		Params: map[string]string{"count": strconv.Itoa(len(all))}})
}

// Pending is a change of trust from the remote that waits for a person.
type Pending struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Agent    string    `json:"agent"`
	OldKeyID string    `json:"old_key_id,omitempty"`
	NewKeyID string    `json:"new_key_id"`
	Commit   string    `json:"commit"`
	Detected time.Time `json:"detected"`
}

// TrustState is what GET /api/trust/pending shows.
type TrustState struct {
	Pending  []Pending `json:"pending"`
	Imported time.Time `json:"imported,omitzero"` // the keys were taken over from the repository
}

// Trust returns the open changes and the import notice.
func (r *Registry) Trust(ctx context.Context) (TrustState, error) {
	st := TrustState{Pending: []Pending{}}
	rows, err := r.o.DB.Read().QueryContext(ctx, `SELECT id, kind, scope, old, new, commit_id, detected FROM pending_trust_changes
		WHERE decided IS NULL ORDER BY detected`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Pending
		var old, newKey sql.NullString
		var detected string
		if err := rows.Scan(&p.ID, &p.Kind, &p.Agent, &old, &newKey, &p.Commit, &detected); err != nil {
			return st, err
		}
		p.OldKeyID, p.Detected = old.String, parseTime(detected)
		if k, err := protocol.ParsePublicKey(newKey.String); err == nil {
			p.NewKeyID = k.ID().String()
		}
		st.Pending = append(st.Pending, p)
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	var imported string
	err = r.o.DB.Read().QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, kvImported).Scan(&imported)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	st.Imported = parseTime(imported)
	return st, nil
}

// AcknowledgeImport removes the import notice; the audit log names who did it (R-16).
func (r *Registry) AcknowledgeImport(ctx context.Context, actor string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM kv WHERE key = ?`, kvImported)
		return err
	}); err != nil {
		return err
	}
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.TrustImportAck, Actor: actor, Result: audit.OK})
}

// Errors of deciding a pending change.
var (
	ErrDecided  = errors.New("agents: the change is no longer open")
	ErrKeyInUse = errors.New("agents: the key belongs to another agent")
)

type pendingRow struct {
	agent, old, commit string
	key                *protocol.PublicKey
}

func (r *Registry) openPending(ctx context.Context, id string) (pendingRow, error) {
	var p pendingRow
	var old, newKey sql.NullString
	err := r.o.DB.Read().QueryRowContext(ctx, `SELECT scope, old, new, commit_id FROM pending_trust_changes WHERE id = ? AND decided IS NULL`, id).
		Scan(&p.agent, &old, &newKey, &p.commit)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrDecided
	}
	if err != nil {
		return p, err
	}
	p.old = old.String
	if p.key, err = protocol.ParsePublicKey(newKey.String); err != nil {
		return p, fmt.Errorf("agents: stored pending key: %w", err)
	}
	return p, nil
}

// Accept makes a pending key change the accepted state (needs reconfirmation, D-2). The
// agent gets the new key; the old one is invalid at once.
func (r *Registry) Accept(ctx context.Context, id, actor string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	p, err := r.openPending(ctx, id)
	if err != nil {
		return err
	}
	// A pending change recorded before reserved names were checked on the way in.
	if err := r.CheckName(p.agent); err != nil {
		return err
	}
	now := r.o.Now()
	r.mu.Lock()
	if other, taken := r.byKey[p.key.ID()]; taken && other.name != p.agent {
		r.mu.Unlock()
		return ErrKeyInUse
	}
	a, exists := r.byName[p.agent]
	r.mu.Unlock()
	err = r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE pending_trust_changes SET decided = ?, decided_by = ?, decision = 'accepted' WHERE id = ? AND decided IS NULL`,
			store.Time(now), actor, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrDecided
		}
		if exists {
			_, err = tx.Exec(`UPDATE agents SET key_id = ?, public_key = ?, enrolled = ? WHERE name = ?`, p.key.ID().String(), p.key.String(), store.Time(now), p.agent)
		} else {
			_, err = tx.Exec(`INSERT INTO agents (name, created, created_by, key_id, public_key, enrolled) VALUES (?, ?, ?, ?, ?, ?)`,
				p.agent, store.Time(now), actor, p.key.ID().String(), p.key.String(), store.Time(now))
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE invites SET invalidated = ? WHERE agent = ? AND used IS NULL AND invalidated IS NULL`, store.Time(now), p.agent)
		return err
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	if !exists {
		a = &agent{name: p.agent, created: now, createdBy: actor, reach: Never, reachSince: now}
		r.byName[p.agent] = a
	}
	if a.key != nil {
		delete(r.byKey, a.key.ID())
		if a.waiter != nil {
			a.waiter.send(sigRevoked)
		}
	}
	a.key, a.enrolled = p.key, now
	a.epoch, a.seq, a.collected, a.objects, a.dirty = "", 0, time.Time{}, nil, false
	r.byKey[p.key.ID()] = a
	r.mu.Unlock()
	r.cancelJobs(ctx, p.agent) // jobs for the old key
	r.changed(p.agent)
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.TrustAccepted, Agent: p.agent, Actor: actor, Result: audit.OK, Commit: p.commit,
		Params: map[string]string{"kind": KindAgentKey, "key_id": p.key.ID().String()}})
}

// Reject keeps the accepted state and writes it back into the repository with a commit
// (O-9): the accepted key, or no file if there was none.
func (r *Registry) Reject(ctx context.Context, id, actor, trigger string) error {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	p, err := r.openPending(ctx, id)
	if err != nil {
		return err
	}
	now := r.o.Now()
	err = r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE pending_trust_changes SET decided = ?, decided_by = ?, decision = 'rejected' WHERE id = ? AND decided IS NULL`,
			store.Time(now), actor, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrDecided
		}
		return nil
	})
	if err != nil {
		return err
	}
	body := r.o.Msgs.Must("commit.trust.rejectedRemove", map[string]string{"commit": p.commit})
	if p.old != "" {
		body = r.o.Msgs.Must("commit.trust.rejectedRestore", map[string]string{"key_id": p.old, "commit": p.commit})
	}
	if _, err := r.mirror(ctx, p.agent, "reject-trust-change", actor, trigger,
		r.o.Msgs.Must("commit.trust.rejected", map[string]string{"agent": p.agent}), body, nil); err != nil {
		return err
	}
	r.changed(p.agent)
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.TrustRejected, Agent: p.agent, Actor: actor, Result: audit.OK, Commit: p.commit,
		Params: map[string]string{"kind": KindAgentKey, "key_id": p.key.ID().String()}})
}

// configLoader serialises loads of the settings.
type configLoader struct {
	mu    sync.Mutex
	dirty chan struct{}
}

// ReloadConfig reads the settings of the current head and reports files that became
// invalid (D-48).
func (r *Registry) ReloadConfig(ctx context.Context) {
	r.loader.mu.Lock()
	defer r.loader.mu.Unlock()
	prev := r.Config()
	c, err := rosdockyml.Load(ctx, r.o.Repo.Head(), prev)
	if err != nil {
		r.log.Error("cannot read the settings files of the repository; the last ones stay in effect", "err", err)
		return
	}
	for _, p := range c.Problems {
		if slices.Contains(prev.Problems, p) {
			continue
		}
		r.log.Warn("a settings file of the repository is invalid; its last valid content stays in effect", "path", p.Path, "problem", p.Message)
		_ = r.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.ConfigInvalid, Actor: audit.ActorBot, Result: audit.Rejected, Commit: c.Commit,
			Params: map[string]string{"path": p.Path, "message": clipText(p.Message, 300)}})
	}
	r.SetConfig(c)
}

// clipText shortens s to at most n bytes without cutting a character in two.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ConfigChanged asks for a reload, for example after the repository adopted changes. It
// never blocks.
func (r *Registry) ConfigChanged() {
	select {
	case r.loader.dirty <- struct{}{}:
	default:
	}
}

// RunConfig reloads the settings at once and after every ConfigChanged, until ctx ends.
func (r *Registry) RunConfig(ctx context.Context) {
	r.ReloadConfig(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.loader.dirty:
			r.ReloadConfig(ctx)
		}
	}
}
