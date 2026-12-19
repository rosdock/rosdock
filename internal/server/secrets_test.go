package server

import (
	"context"
	"encoding/json/v2"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// Stage B3 over the browser API (prompt 6.8, D-152): set up the encryption, encrypt a file,
// add and remove a key. Neither the private key nor a value is in an answer, in the log or in
// the data directory outside the key file (M-API-05, M-SEC-01).
func TestSecretsAPI(t *testing.T) {
	if os.Getenv("ROSDOCK_TEST_SOPS") == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("ROSDOCK_TEST_SOPS is required in CI")
		}
		t.Skip("ROSDOCK_TEST_SOPS is not set")
	}
	const canary = "canary-value-3b9d"
	var log syncBuffer
	p := testPartsWith(t, &log)
	dir := filepath.Dir(p.db.Path())
	ctx := context.Background()
	// The canary is in a readable file, as somebody may have put it there before.
	if _, err := p.repo.Commit(ctx, repo.Change{Action: "test", Author: "a", Trigger: "a",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			return repo.Edit{Subject: "test", Write: map[string]repo.File{
				"nas/shop/.env": {Data: []byte("PW=" + canary + "\n")}, "nas/bad/.env": {Data: []byte("A=1\n" + canary + "\n")}}}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	var answers strings.Builder
	send := func(method, path, body string, want int, code string) {
		t.Helper()
		hdr := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf}
		if body != "" {
			hdr = append(hdr, "Content-Type", "application/json")
		}
		w := call(p.handler, method, path, body, hdr...)
		answers.WriteString(w.Body.String())
		if w.Code != want || (code != "" && errCode(w) != code) || (want == http.StatusOK && strings.TrimSpace(w.Body.String()) != `{"skipped":[]}`) {
			t.Errorf("%s %s: %d %s, want %d %s", method, path, w.Code, w.Body, want, code)
		}
	}
	status := func() (st secrets.Status) {
		t.Helper()
		w := call(p.handler, http.MethodGet, "/api/secrets", "", "Cookie", cookie)
		answers.WriteString(w.Body.String())
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const confirm = "/api/confirm/secrets/"
	encrypt := func(path string) string { return body(map[string]any{"paths": []string{path}}) }

	if st := status(); st.State != secrets.StateNone || len(st.Files) != 2 {
		t.Fatalf("%+v", st)
	}
	// Everything about the key needs the second confirmation (prompt 5.2).
	send(http.MethodPost, confirm+"key", "", http.StatusForbidden, "auth.reconfirm.required")
	w := call(p.handler, http.MethodPost, "/api/confirm/session", `{"password":"`+testPassword+`"}`,
		"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	var session struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil || w.Code != http.StatusOK {
		t.Fatalf("confirm: %d %v", w.Code, err)
	}
	csrf = session.CSRF
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			cookie = c.Name + "=" + c.Value // confirming renews the session
		}
	}
	send(http.MethodPost, confirm+"key", "", http.StatusNoContent, "")
	send(http.MethodPost, confirm+"key", "", http.StatusConflict, api.CodeSecretsExists)
	send(http.MethodPost, "/api/secrets/encrypt", encrypt("nas/shop/.env"), http.StatusConflict, api.CodeSecretsNotReady)
	st := status()
	send(http.MethodPost, confirm+"key-backed-up", `{"shown":[]}`, http.StatusConflict, api.CodeSecretsChanged)
	send(http.MethodPost, confirm+"key-backed-up", body(map[string]any{"shown": []string{st.Recipients[0].ID}}), http.StatusOK, "")
	send(http.MethodPost, "/api/secrets/encrypt", encrypt("nas/shop/.env"), http.StatusNoContent, "")
	send(http.MethodPost, "/api/secrets/encrypt", encrypt("nas/bad/.env"), http.StatusConflict, api.CodeSecretsLine)
	send(http.MethodPost, "/api/secrets/encrypt", encrypt("nas/none/.env"), http.StatusBadRequest, api.CodeSecretsFile)
	private, public, err := secrets.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	recipient := func(name, key string) string { return body(map[string]string{"name": name, "key": key}) }
	// A private key sent by mistake is refused and never repeated.
	send(http.MethodPost, confirm+"recipients", recipient("x", private), http.StatusBadRequest, api.CodeSecretsRecipient)
	send(http.MethodPost, confirm+"recipients", recipient("", public), http.StatusBadRequest, api.CodeSecretsName)
	send(http.MethodPost, confirm+"recipients", recipient(private[:40], public), http.StatusBadRequest, api.CodeSecretsName)
	send(http.MethodPost, confirm+"recipients", recipient("Emergency", public), http.StatusOK, "")
	send(http.MethodDelete, confirm+"recipients/"+st.Recipients[0].ID, "", http.StatusConflict, api.CodeSecretsOwn)
	send(http.MethodDelete, confirm+"recipients/"+secrets.ID(public), "", http.StatusOK, "")
	send(http.MethodDelete, confirm+"recipients/none", "", http.StatusNotFound, api.CodeSecretsUnknown)
	send(http.MethodPost, confirm+"recipients/review", `{"accept":true,"shown":[]}`, http.StatusConflict, api.CodeSecretsChanged)
	if st := status(); st.State != secrets.StateReady || len(st.Recipients) != 1 || st.Files[1].Path != "nas/shop/.env" || st.Files[1].State != secrets.FileEncrypted {
		t.Errorf("%+v", st)
	}

	w = call(p.handler, http.MethodGet, "/api/audit", "", "Cookie", cookie)
	answers.WriteString(w.Body.String())
	for _, code := range []string{"secrets.key.created", "secrets.key.confirmed", "secrets.files.encrypted", "secrets.recipient.added", "secrets.recipient.removed"} {
		if !strings.Contains(w.Body.String(), code) {
			t.Errorf("no entry %s in the log", code)
		}
	}
	key, err := os.ReadFile(filepath.Join(dir, secrets.KeyFile))
	if err != nil || !strings.HasPrefix(string(key), "AGE-SECRET-KEY-PQ-1") {
		t.Fatalf("the key file: %v", err)
	}
	own := strings.TrimSpace(string(key))
	for _, secret := range []string{canary, own, private} {
		if strings.Contains(answers.String(), secret) || strings.Contains(log.String(), secret) {
			t.Error("a secret is in an answer or in the log")
		}
	}
	// The repository keeps the readable file of before in its history, so only keys count here.
	if err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || name == filepath.Join(dir, secrets.KeyFile) {
			return err
		}
		b, err := os.ReadFile(name) // #nosec G304 -- test
		if strings.Contains(string(b), own) || strings.Contains(string(b), private) {
			t.Errorf("a private key is in %s", name)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
