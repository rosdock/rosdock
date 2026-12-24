package agents

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/internal/version"
)

// InviteLifetime is how long an invite is valid (prompt 6.12).
const InviteLifetime = 15 * time.Minute

// Purposes of an invite.
const (
	PurposeNew     = "new"
	PurposeReplace = "replace"
)

// Errors of invites and actions; the API turns them into codes.
var (
	ErrName         = errors.New("agents: invalid or reserved name")
	ErrSite         = errors.New("agents: invalid site")
	ErrExists       = errors.New("agents: the agent is enrolled")
	ErrNeedsReplace = errors.New("agents: the agent was revoked; replace it")
	ErrURLs         = errors.New("agents: invalid server addresses")
)

// InviteRequest asks for an invite.
type InviteRequest struct {
	Name    string
	Site    string   // optional, only when the agent is created
	URLs    []string // the server addresses for this agent; empty: the default list
	Actor   string   // for the audit log and as commit author
	Trigger string   // Rosdock-Trigger of the commit
	Replace bool     // revoke the current key first (purpose replace)
}

// Invite is the answer to an invite: the token is shown once and never stored (prompt 5.11).
type Invite struct {
	Agent       string    `json:"agent"`
	Token       string    `json:"token"`
	Purpose     string    `json:"purpose"`
	Expires     time.Time `json:"expires"`
	ServerURLs  []string  `json:"server_urls"`
	Fingerprint string    `json:"server_fingerprint"`
	Created     bool      `json:"created"` // the agent was created by this invite
	Commands    string    `json:"commands"`
}

// CheckName checks a new agent name: a DNS name (prompt 5.6), not the name of the server in
// the protocol and not the server's own host.
func (r *Registry) CheckName(name string) error {
	if names.Agent(name) != nil || name == protocol.ServerName || name == r.o.HostName {
		return ErrName
	}
	return nil
}

// Invite creates an agent if needed and an invite for it (prompt 6.12, D-50): an agent
// that has never enrolled gets a new token and its old one becomes invalid; an enrolled
// agent is refused, unless the request replaces it.
func (r *Registry) Invite(ctx context.Context, req InviteRequest) (*Invite, error) {
	ctx, cancel := detach(ctx) // a change runs to its end without its request
	defer cancel()
	if err := r.CheckName(req.Name); err != nil {
		return nil, err
	}
	if req.Site != "" && !rosdockyml.SitePattern.MatchString(req.Site) {
		return nil, ErrSite
	}
	urls := req.URLs
	if len(urls) == 0 {
		urls = r.o.DefaultURLs
	}
	if err := checkURLs(urls); err != nil {
		return nil, err
	}
	r.mu.Lock()
	a, exists := r.byName[req.Name]
	var hasKey, wasRevoked bool
	if exists {
		hasKey, wasRevoked = a.key != nil, !a.revoked.IsZero()
	}
	site := r.config.SiteOf[req.Name]
	r.mu.Unlock()

	purpose := PurposeNew
	switch {
	case req.Replace:
		if !exists {
			return nil, ErrNotFound
		}
		purpose = PurposeReplace
		if hasKey {
			if err := r.Revoke(ctx, req.Name, req.Actor, req.Trigger, audit.ReasonReplace); err != nil {
				return nil, err
			}
		}
	case hasKey:
		return nil, ErrExists
	case wasRevoked:
		return nil, ErrNeedsReplace
	}
	if exists && req.Site != "" && req.Site != site {
		return nil, ErrSite
	}
	created := false
	if !exists {
		if err := r.create(ctx, req); err != nil {
			return nil, err
		}
		created = true
	}
	now := r.o.Now()
	tok := protocol.NewInviteToken(r.o.Key.Public().Fingerprint())
	hash := tok.Hash()
	expires := now.Add(InviteLifetime)
	err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE invites SET invalidated = ? WHERE agent = ? AND used IS NULL AND invalidated IS NULL`,
			store.Time(now), req.Name); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO invites (id, token_hash, agent, purpose, created, created_by, expires) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			tok.ID, hash[:], req.Name, purpose, store.Time(now), req.Actor, store.Time(expires))
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentInvited, Agent: req.Name, Actor: req.Actor, Result: audit.OK,
		Params: map[string]string{"purpose": purpose, "expires": store.Time(expires)}}); err != nil {
		return nil, err
	}
	r.changed(req.Name)
	inv := &Invite{Agent: req.Name, Token: tok.String(), Purpose: purpose, Expires: expires, ServerURLs: urls,
		Fingerprint: r.o.Key.Public().Fingerprint().String(), Created: created}
	inv.Commands = Commands(inv)
	return inv, nil
}

func checkURLs(urls []string) error {
	if len(urls) == 0 || len(urls) > 16 {
		return ErrURLs
	}
	seen := map[string]bool{}
	for _, u := range urls {
		rest, ok := strings.CutPrefix(u, "https://")
		if !ok {
			rest, ok = strings.CutPrefix(u, "http://")
		}
		host, path, _ := strings.Cut(rest, "/")
		if !ok || host == "" || path != "" || seen[u] || len(u) > 2048 || strings.ContainsAny(u, " '\"\\`$\n\r\t@?#") {
			return ErrURLs
		}
		seen[u] = true
	}
	return nil
}

// create makes the folder of a new agent in the repository (and its entry in the site), then
// its row. Without the commit, nothing is created.
func (r *Registry) create(ctx context.Context, req InviteRequest) error {
	subject := r.o.Msgs.Must("commit.agent.created", map[string]string{"agent": req.Name})
	if req.Site != "" {
		subject = r.o.Msgs.Must("commit.agent.createdSite", map[string]string{"agent": req.Name, "site": req.Site})
	}
	_, err := r.o.Repo.Commit(ctx, repo.Change{Action: "create-agent", Author: req.Actor, Trigger: req.Trigger,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			e := repo.Edit{Write: map[string]repo.File{}, Subject: subject}
			if _, err := head.ReadFile(ctx, rosdockyml.AgentPath(req.Name)); errors.Is(err, repo.ErrNotFound) {
				e.Write[rosdockyml.AgentPath(req.Name)] = repo.File{Data: rosdockyml.NewAgentFile(req.Name)}
			} else if err != nil {
				return e, err
			}
			if req.Site != "" {
				cur, err := head.ReadFile(ctx, rosdockyml.GlobalPath)
				if errors.Is(err, repo.ErrNotFound) {
					cur, err = rosdockyml.NewGlobalFile(), nil
				}
				if err != nil {
					return e, err
				}
				next, err := rosdockyml.AddToSite(cur, req.Site, req.Name)
				if err != nil {
					return e, fmt.Errorf("%w: %v", ErrSite, err)
				}
				e.Write[rosdockyml.GlobalPath] = repo.File{Data: next}
			}
			e.Body = r.o.Msgs.Must("commit.files", map[string]string{"files": strings.Join(keys(e.Write), ", ")})
			return e, nil
		}})
	if err != nil && !errors.Is(err, repo.ErrNoChange) {
		return err
	}
	now := r.o.Now()
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO agents (name, created, created_by) VALUES (?, ?, ?)`, req.Name, store.Time(now), req.Actor)
		return err
	}); err != nil {
		return err
	}
	r.mu.Lock()
	r.byName[req.Name] = &agent{name: req.Name, created: now, createdBy: req.Actor, reach: Never, reachSince: now}
	r.mu.Unlock()
	r.ReloadConfig(ctx)
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentCreated, Agent: req.Name, Actor: req.Actor, Result: audit.OK,
		Params: map[string]string{"site": req.Site}})
}

func keys(m map[string]repo.File) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

// AgentDir is rosdock's own folder on a host, outside the stacks directory /opt/docker, so
// that the agent's key in its data folder never becomes part of a stack (D-19, D-91).
const AgentDir = "/opt/rosdock"

// Commands returns the block to paste on the new host (prompt 6.12, D-51): it writes the
// Compose file of the agent and the token into AgentDir and starts it. Every value in it is
// checked: the token is base64url and dots, the addresses have no quotes.
func Commands(inv *Invite) string {
	var b strings.Builder
	b.WriteString("mkdir -p " + AgentDir + "/secrets && cd " + AgentDir + " && \\\n")
	b.WriteString("(umask 077 && printf '%s\\n' '" + inv.Token + "' > secrets/invite-token) && \\\n")
	b.WriteString("cat > compose.yaml <<'EOF'\n")
	b.WriteString(ComposeFile(inv.ServerURLs))
	b.WriteString("EOF\n")
	b.WriteString("docker compose up -d\n")
	return b.String()
}

// ComposeFile is the Compose file of an agent, hardened as in examples/agent/compose.yaml.
func ComposeFile(urls []string) string {
	insecure := ""
	for _, u := range urls {
		if strings.HasPrefix(u, "http://") {
			insecure = "      ROSDOCK_AGENT_INSECURE_HTTP_ENABLED: \"true\"\n"
		}
	}
	return `# rosdock-agent (prompt 6.12). Delete secrets/invite-token and the variable
# ROSDOCK_AGENT_INVITE_TOKEN_FILE once the agent shows as connected.
name: rosdock
services:
  rosdock-agent:
    image: ` + version.AgentImage + `
    container_name: rosdock-agent
    restart: unless-stopped
    read_only: true
    cap_drop: [ALL]
    cap_add: [CHOWN, DAC_OVERRIDE, FOWNER]
    security_opt: ["no-new-privileges:true"]
    tmpfs: [/tmp]
    environment:
      ROSDOCK_AGENT_SERVER_URLS: "` + strings.Join(urls, ", ") + `"
      ROSDOCK_AGENT_INVITE_TOKEN_FILE: /run/rosdock/invite-token
` + insecure + `    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ./data:/data
      - ./secrets:/run/rosdock:ro
      # Your stacks: rosdock shows and deploys them (ROSDOCK_DOCKER_STACKS_DIR).
      - /opt/docker:/opt/docker
    networks: [rosdock-agent]
    healthcheck:
      test: ["CMD", "/usr/local/bin/rosdock-agent", "healthcheck"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 30s
networks:
  rosdock-agent:
    name: rosdock-agent
    ipam:
      config:
        - subnet: 172.30.0.16/28
`
}

// ServeServerKey is GET /agent/v1/server-key: the server's public key string, without a
// signature; the agent checks it against the fingerprint in its invite (architecture 5.6).
func (r *Registry) ServeServerKey(w http.ResponseWriter, req *http.Request) {
	now := r.o.Now()
	ip := clientAddr(req, r.o.Trusted)
	if _, ok := r.failures.blocked(ip, now); !ok {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	// Counted like other requests without a key (architecture 7.1).
	r.failures.add(ip, now)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(r.o.Key.Public().String()))
}

var errInvite = errors.New("invite refused")

// ServeEnroll is POST /agent/v1/enroll (architecture 5.6, M-PROTO-11).
func (r *Registry) ServeEnroll(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxSmallRequest, maxPlain: protocol.MaxSmallRequest,
		types: []string{protocol.TypeEnroll}, enroll: true})
	if !ok {
		return
	}
	var e protocol.Enroll
	if err := in.msg.DecodeBody(&e); err != nil || e.Check() != nil || !protocol.ValidPlatform(e.Platform) {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	name, err := r.enroll(req.Context(), in, e)
	if err != nil {
		if errors.Is(err, errInvite) {
			r.fail(req.Context(), in.ip, r.o.Now(), "an enrollment with an unknown, used or expired invite was refused")
			r.throttled(req.Context(), audit.AgentEnrollRefused, "", in.ip, audit.Warn)
			r.sealError(w, in, nil, http.StatusUnauthorized, protocol.CodeInviteInvalid, nil)
			return
		}
		r.log.Error("an enrollment failed inside rosdock; check the data directory", "err", err)
		r.sealError(w, in, nil, http.StatusInternalServerError, protocol.CodeInternal, nil)
		return
	}
	r.reply(w, in, http.StatusOK, protocol.TypeEnrollOK, protocol.EnrollOK{
		Agent: name, KeyID: in.key.ID().String(), PollTimeoutSeconds: int(r.o.PollTimeout.Seconds()),
	})
}

// enroll checks the invite and binds the key to its agent. A repeated enrollment with the
// same key succeeds again, so that a lost answer does not lose the agent.
func (r *Registry) enroll(ctx context.Context, in *inbound, e protocol.Enroll) (string, error) {
	tok, err := protocol.ParseInviteToken(e.InviteToken)
	if err != nil || tok.Fingerprint != r.o.Key.Public().Fingerprint() {
		return "", errInvite
	}
	var name, purpose, expires, createdBy string
	var hash []byte
	var used, usedKey, invalidated sql.NullString
	err = r.o.DB.Read().QueryRowContext(ctx, `SELECT agent, purpose, expires, created_by, token_hash, used, used_key_id, invalidated
		FROM invites WHERE id = ?`, tok.ID).Scan(&name, &purpose, &expires, &createdBy, &hash, &used, &usedKey, &invalidated)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errInvite
	}
	if err != nil {
		return "", err
	}
	want := tok.Hash()
	if subtle.ConstantTimeCompare(hash, want[:]) != 1 {
		return "", errInvite
	}
	keyID := in.key.ID()
	now := r.o.Now()
	if used.Valid {
		// A repeat: only with the key that used it, and only while that key is accepted.
		r.mu.Lock()
		a := r.byKey[keyID]
		r.mu.Unlock()
		if usedKey.String == keyID.String() && a != nil && a.name == name {
			return name, nil
		}
		return "", errInvite
	}
	if invalidated.Valid || !now.Before(parseTime(expires)) {
		return "", errInvite
	}
	r.mu.Lock()
	a, ok := r.byName[name]
	_, taken := r.byKey[keyID]
	free := ok && a.key == nil
	r.mu.Unlock()
	if !free || taken {
		return "", errInvite
	}
	var changed int64
	err = r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE invites SET used = ?, used_key_id = ? WHERE id = ? AND used IS NULL AND invalidated IS NULL`,
			store.Time(now), keyID.String(), tok.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errInvite
		}
		res, err = tx.Exec(`UPDATE agents SET key_id = ?, public_key = ?, enrolled = ?, version = ?, platform = ?, warning_code = NULL, warning_time = NULL
			WHERE name = ? AND key_id IS NULL`, keyID.String(), in.key.String(), store.Time(now), e.Version, e.Platform, name)
		if err != nil {
			return err
		}
		if changed, _ = res.RowsAffected(); changed != 1 {
			return errInvite
		}
		_, err = tx.Exec(`UPDATE pending_trust_changes SET decided = ?, decided_by = ?, decision = 'superseded' WHERE scope = ? AND decided IS NULL`,
			store.Time(now), audit.ActorBot, name)
		return err
	})
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	a.key, a.enrolled, a.version, a.platform = in.key, now, e.Version, e.Platform
	a.warningCode, a.warningTime = "", time.Time{}
	a.epoch, a.seq, a.objects, a.collected, a.dirty = "", 0, nil, time.Time{}, false
	r.byKey[keyID] = a
	r.contact(a, now)
	r.mu.Unlock()
	r.log.Info("agent enrolled", "agent", name, "public_id", keyID.String(), "platform", e.Platform)
	if err := r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentEnrolled, Agent: name, Actor: audit.ActorBot, Result: audit.OK,
		Params: map[string]string{"key_id": keyID.String(), "platform": e.Platform, "version": e.Version, "ip": in.ip.String(), "invited_by": createdBy}}); err != nil {
		return "", err
	}
	// The repository follows in the background: the agent must not wait for a slow remote.
	r.mirrorAsync(name, "enroll-agent", audit.ActorBot, audit.ActorBot+": enrollment",
		r.o.Msgs.Must("commit.agent.enrolled", map[string]string{"agent": name}),
		r.o.Msgs.Must("commit.agent.enrolledBody", map[string]string{"key_id": keyID.String(), "platform": e.Platform, "version": e.Version}))
	r.changed(name)
	return name, nil
}

// KeyPath is the mirror of an agent's accepted key in the repository (prompt 6.1).
func KeyPath(agent string) string {
	return "_agents/" + agent + ".pub"
}

// mirrorEdit writes the accepted key of name, or removes the file if there is none.
func (r *Registry) mirrorEdit(name string, e *repo.Edit) {
	r.mu.Lock()
	var key string
	if a, ok := r.byName[name]; ok && a.key != nil {
		key = a.key.String()
	}
	r.mu.Unlock()
	if key == "" {
		e.Delete = append(e.Delete, KeyPath(name))
		return
	}
	if e.Write == nil {
		e.Write = map[string]repo.File{}
	}
	e.Write[KeyPath(name)] = repo.File{Data: []byte(key + "\n")}
}

// changeTimeout bounds a change of the repository that runs on without its request.
const changeTimeout = 5 * time.Minute

// detach keeps a change running when its request ends, for example because the browser
// closed the page: memory, database, audit log and repository must not stay half changed.
// Every action that changes something starts with it.
func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), changeTimeout)
}

// mirror commits the trust state of name, plus extra changes; the message describes the
// action. Nothing to change is no error. The commit finishes even if ctx ends (detach).
func (r *Registry) mirror(ctx context.Context, name, action, author, trigger, subject, body string,
	extra func(context.Context, *repo.Snapshot, *repo.Edit) error) (string, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	c, err := r.o.Repo.Commit(ctx, repo.Change{Action: action, Author: author, Trigger: trigger,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			e := repo.Edit{Subject: subject, Body: body}
			r.mirrorEdit(name, &e)
			if extra != nil {
				if err := extra(ctx, head, &e); err != nil {
					return e, err
				}
			}
			return e, nil
		}})
	if errors.Is(err, repo.ErrNoChange) {
		return "", nil
	}
	if err != nil {
		r.log.Error("a change could not be committed; repository and rosdock may differ until the next change of this agent", "agent", name, "action", action, "err", err)
		_ = r.o.Audit.Record(context.WithoutCancel(ctx), audit.Entry{Level: audit.Error, Code: audit.RepoCommitFailed, Agent: name, Actor: audit.ActorBot,
			Result: audit.Failed, Params: map[string]string{"action": action}})
	}
	r.ReloadConfig(ctx)
	return c, err
}

func (r *Registry) mirrorAsync(name, action, author, trigger, subject, body string) {
	r.commits.Add(1)
	go func() {
		defer r.commits.Done()
		_, _ = r.mirror(context.Background(), name, action, author, trigger, subject, body, nil)
	}()
}

// newID returns an ID for records of this package.
func newID() string { return ids.New() }
