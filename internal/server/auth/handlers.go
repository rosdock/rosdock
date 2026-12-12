package auth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// maxAuthBody bounds the body of login and reconfirmation.
const maxAuthBody = 4 << 10

// Routes returns the endpoints of the login (architecture 7.1).
func (a *Auth) Routes() []httpserver.Route {
	return []httpserver.Route{
		{Method: http.MethodPost, Path: "/api/auth/login", Class: httpserver.Public, Handler: a.login},
		{Method: http.MethodGet, Path: sessionRoute, Class: httpserver.Session, Handler: a.session},
		{Method: http.MethodPost, Path: "/api/auth/logout", Class: httpserver.Session, Handler: a.logout},
		{Method: http.MethodPost, Path: "/api/confirm/session", Class: httpserver.Reconfirm, Handler: a.reconfirm},
	}
}

type credentialsBody struct {
	Password string `json:"password"`
	TOTP     string `json:"totp"`
	Text     string `json:"text"`
}

// SessionInfo is the answer of GET /api/auth/session and of a login.
type SessionInfo struct {
	Actor            string     `json:"actor"`
	Mode             string     `json:"mode"`
	CSRF             string     `json:"csrf"`
	ReconfirmedUntil *time.Time `json:"reconfirmed_until,omitempty"`
	// Confirm says what the reconfirmation asks for. With neither password nor TOTP set,
	// the user types their own user name (mode proxy only).
	Confirm struct {
		Password bool `json:"password"`
		TOTP     bool `json:"totp"`
		Text     bool `json:"text"`
	} `json:"confirm"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Debug    bool   `json:"debug"`
	Timezone Zones  `json:"timezone"`
}

func (a *Auth) info(sess *Session) SessionInfo {
	i := SessionInfo{Actor: sess.Actor, Mode: a.mode, CSRF: sess.CSRF(), Version: a.version, Commit: a.commit, Debug: a.debug, Timezone: a.zones}
	if now := a.now(); sess.Reconfirmed(now) {
		t := sess.ReconfirmedUntil
		i.ReconfirmedUntil = &t
	}
	i.Confirm.Password = a.creds.HasPassword()
	i.Confirm.TOTP = a.creds.HasTOTP()
	i.Confirm.Text = !i.Confirm.Password && !i.Confirm.TOTP
	return i
}

// login is POST /api/auth/login, mode password only (M-AUTH-01 … M-AUTH-04). Every wrong
// answer is the same, whichever factor failed; the audit log names it.
func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.mode != config.ModePassword {
		httpserver.WriteError(w, http.StatusConflict, codeLoginUnavailable, nil)
		return
	}
	// A login from another site would sign the browser in to the attacker's session.
	if r.Header.Get("Origin") != a.origin {
		httpserver.WriteError(w, http.StatusForbidden, codeOrigin, nil)
		return
	}
	ip := ClientAddr(r, a.trusted)
	if d := a.limiter.Allow(ip); !d.Allowed {
		a.tooMany(ctx, w, d)
		return
	}
	var body credentialsBody
	if !httpserver.ReadJSON(w, r, maxAuthBody, &body) {
		return
	}
	factor, err := a.creds.Check(ctx, body.Password, body.TOTP)
	if err != nil {
		a.internal(w, err)
		return
	}
	if factor != "" {
		a.failed(ctx, r, audit.LoginFailed, audit.ActorUser, factor)
		httpserver.WriteError(w, http.StatusUnauthorized, codeLoginInvalid, nil)
		return
	}
	a.limiter.Success(ip)
	sess, err := a.startSession(ctx, w, r, audit.ActorUser)
	if err != nil {
		a.internal(w, err)
		return
	}
	if err := a.record(ctx, audit.Info, audit.LoginSucceeded, sess.Actor, audit.OK, r, nil); err != nil {
		a.abort(ctx, w, sess, err)
		return
	}
	a.log.Info("a user logged in", logx.KeyArea, "auth", "actor", sess.Actor)
	httpserver.WriteJSON(w, http.StatusOK, a.info(sess))
}

// failed records a failed login or reconfirmation and counts it for the limits. A lock
// gets its own entry.
func (a *Auth) failed(ctx context.Context, r *http.Request, code, actor, factor string) {
	ip := ClientAddr(r, a.trusted)
	locked := a.limiter.Failure(ip)
	a.log.Warn("a login or reconfirmation failed", logx.KeyArea, "auth", "ip", ip.String(), "factor", factor)
	_ = a.record(ctx, audit.Warn, code, actor, audit.Rejected, r, map[string]string{"factor": factor})
	if locked {
		a.log.Warn("an address is locked out after too many failed logins", logx.KeyArea, "auth", "ip", ip.String(),
			"minutes", int(lockDuration.Minutes()))
		_ = a.record(ctx, audit.Warn, audit.Locked, audit.ActorBot, audit.Rejected, r,
			map[string]string{"minutes": strconv.Itoa(int(lockDuration.Minutes()))})
	}
}

// abort ends a session whose start could not be recorded: no login without an audit entry.
func (a *Auth) abort(ctx context.Context, w http.ResponseWriter, sess *Session, err error) {
	_ = a.sessions.remove(context.WithoutCancel(ctx), sess.hash)
	a.clearCookie(w)
	a.internal(w, err)
}

// session is GET /api/auth/session: who is logged in, the CSRF token, and what the
// reconfirmation asks for. In mode proxy it is the request that starts a session.
func (a *Auth) session(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, a.info(SessionFrom(r.Context())))
}

// logout is POST /api/auth/logout. The session ends at once, with its open streams
// (M-AUTH-11).
func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess := SessionFrom(ctx)
	if err := a.sessions.remove(ctx, sess.hash); err != nil {
		a.internal(w, err)
		return
	}
	a.clearCookie(w)
	a.mu.Lock()
	fns := append([]func([32]byte){}, a.onLogout...)
	a.mu.Unlock()
	for _, fn := range fns {
		fn(sess.hash)
	}
	_ = a.record(ctx, audit.Info, audit.Logout, sess.Actor, audit.OK, r, nil)
	w.WriteHeader(http.StatusNoContent)
}

// reconfirm is POST /api/confirm/session (prompt 5.2): the password and the TOTP code if
// set, otherwise in mode proxy the own user name. It counts for the same limits as the
// login.
func (a *Auth) reconfirm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess := SessionFrom(ctx)
	ip := ClientAddr(r, a.trusted)
	if d := a.limiter.Allow(ip); !d.Allowed {
		a.tooMany(ctx, w, d)
		return
	}
	var body credentialsBody
	if !httpserver.ReadJSON(w, r, maxAuthBody, &body) {
		return
	}
	var factor string
	if a.creds.HasPassword() || a.creds.HasTOTP() {
		var err error
		if factor, err = a.creds.Check(ctx, body.Password, body.TOTP); err != nil {
			a.internal(w, err)
			return
		}
	} else if subtle.ConstantTimeCompare([]byte(body.Text), []byte(sess.Actor)) != 1 {
		factor = FactorText
	}
	if factor != "" {
		a.failed(ctx, r, audit.ReconfirmFailed, sess.Actor, factor)
		httpserver.WriteError(w, http.StatusForbidden, codeReconfirmInvalid, nil)
		return
	}
	a.limiter.Success(ip)
	until := a.now().UTC().Add(reconfirmFor).Truncate(time.Millisecond)
	if err := a.record(ctx, audit.Info, audit.Reconfirmed, sess.Actor, audit.OK, r, nil); err != nil {
		a.internal(w, err)
		return
	}
	if err := a.sessions.setReconfirmed(ctx, sess, until); err != nil {
		a.internal(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, a.info(sess))
}
