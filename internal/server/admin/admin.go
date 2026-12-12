// Package admin is the server's local admin socket (architecture 7.6, D-16): a Unix socket
// in the data directory, mode 0600, that serves only "rosdock-server agent invite". Whoever
// can open it can already read the server's keys in the same directory, so it adds no
// privilege; it exists because only the running server may write the database and the
// repository.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/netx"
	"github.com/rosdock/rosdock/internal/server/agents"
)

// SocketName is the socket in the data directory.
const SocketName = "admin.sock"

// Actor is the name of the command line in the audit log and in commits (architecture 7.6).
const Actor = "rosdock-cli"

// InviteRequest is what the command line sends.
type InviteRequest struct {
	Name       string   `json:"name"`
	Site       string   `json:"site"`
	ServerURLs []string `json:"server_urls"`
	Replace    bool     `json:"replace"`
}

// Answer is what the server answers: the invite, or an error code.
type Answer struct {
	Invite *agents.Invite `json:"invite,omitempty"`
	Error  string         `json:"error,omitempty"`
}

// Listen creates the socket in dataDir with mode 0600. A socket left over from an earlier
// run is replaced; anything else at its path stops the start.
func Listen(dataDir string) (net.Listener, error) {
	path := filepath.Join(dataDir, SocketName)
	if st, err := os.Lstat(path); err == nil {
		if st.Mode().Type() != fs.ModeSocket {
			return nil, fmt.Errorf("admin: %s exists and is not a socket; remove it", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// Serve answers on ln until ctx ends.
func Serve(ctx context.Context, ln net.Listener, reg *agents.Registry, log *slog.Logger) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /invite", func(w http.ResponseWriter, r *http.Request) {
		var req InviteRequest
		dec := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeAnswer(w, http.StatusBadRequest, Answer{Error: "bad request"})
			return
		}
		inv, err := reg.Invite(r.Context(), agents.InviteRequest{Name: req.Name, Site: req.Site, URLs: req.ServerURLs,
			Actor: Actor, Trigger: Actor, Replace: req.Replace})
		if err != nil {
			status, msg := http.StatusInternalServerError, "the invite failed; see the server's console log"
			switch {
			case errors.Is(err, agents.ErrName):
				status, msg = http.StatusBadRequest, "invalid or reserved agent name"
			case errors.Is(err, agents.ErrSite):
				status, msg = http.StatusBadRequest, "invalid site, or the agent is in another site"
			case errors.Is(err, agents.ErrURLs):
				status, msg = http.StatusBadRequest, "invalid server addresses"
			case errors.Is(err, agents.ErrExists):
				status, msg = http.StatusConflict, "the agent is enrolled; use --replace to give it a new key"
			case errors.Is(err, agents.ErrNeedsReplace):
				status, msg = http.StatusConflict, "the agent was revoked; use --replace"
			case errors.Is(err, agents.ErrNotFound):
				status, msg = http.StatusNotFound, "there is no such agent to replace"
			default:
				log.Error("an invite from the command line failed", logx.KeyArea, "admin", "err", err)
			}
			writeAnswer(w, status, Answer{Error: msg})
			return
		}
		writeAnswer(w, http.StatusCreated, Answer{Invite: inv})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("the admin socket stopped", logx.KeyArea, "admin", "err", err)
	}
}

func writeAnswer(w http.ResponseWriter, status int, a Answer) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(a)
}

// Invite asks the running server through the socket in dataDir.
func Invite(ctx context.Context, dataDir string, req InviteRequest) (*agents.Invite, error) {
	path := filepath.Join(dataDir, SocketName)
	c, err := netx.NewUnixClient(path, func(r *http.Request) error {
		if r.Method != http.MethodPost || r.URL.Path != "/invite" {
			return errors.New("admin: only POST /invite")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	body, _ := json.Marshal(req)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://admin/invite", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(r)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the running server at %s: %w", path, err)
	}
	defer resp.Body.Close()
	var a Answer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&a); err != nil {
		return nil, fmt.Errorf("unexpected answer of the server (HTTP %d)", resp.StatusCode)
	}
	if a.Error != "" || a.Invite == nil {
		return nil, errors.New(a.Error)
	}
	return a.Invite, nil
}
