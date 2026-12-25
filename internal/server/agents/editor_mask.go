package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/secrets"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// Blacking out in the editor (D-188). Old texts of a stack may hold a value that now is in a
// secret file of the stack, from before it was moved there (D-163, D-165); the history shows them
// with every such value as ***. And the error of Compose for a draft could hand back what a
// person wrote around a value of the .env: it comes back blacked out, and not at all while it
// holds a part of a value.

// maxMaskSecretFiles and maxMaskSecretBytes bound the secret files of a stack read for blacking
// out: as many bytes as a deploy carries.
const (
	maxMaskSecretFiles = 50
	maxMaskSecretBytes = protocol.MaxPayloadBytes
)

// secretFile is a secret file of a stack, decrypted.
type secretFile struct {
	path string
	data []byte
}

// secretValues returns the values of secret files. An environment file gives its values and,
// unless only for parts (the parts that withhold an error), its lines; any other secret file (a
// key, a certificate, a token) gives every line and what reads like a value in it, since a line
// of Base64 or a token can hold = or : without being KEY=value.
func secretValues(files []secretFile, parts bool) []string {
	var values []string
	for _, f := range files {
		values = append(values, hostrun.SecretValues([][]byte{f.data}, !parts || !protocol.EnvFile(f.path))...)
	}
	return values
}

// maskWindow is the length of a part of a value that withholds the error of a draft.
const maskWindow = hostrun.MinSecret

// maxMaskWindows bounds the parts of values the error of a draft is compared with; with more,
// the error is withheld.
const maxMaskWindows = 1 << 18

// masker replaces values, and the forms Go and JSON quote them in, with ***.
type masker struct{ r *strings.Replacer }

// newMasker blacks out values of at least hostrun.MinSecret bytes, longest first so that a value
// inside another is not left half; nil without any.
// forms returns v and the forms it takes in a quoted string of Go and of JSON (with and without
// the escaping of HTML), each with and without its quotes.
func forms(v string) []string {
	q := strconv.Quote(v)
	out := []string{v, q, q[1 : len(q)-1]}
	for _, html := range []bool{true, false} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(html)
		if enc.Encode(v) == nil {
			j := strings.TrimSuffix(b.String(), "\n")
			out = append(out, j, j[1:len(j)-1])
		}
	}
	return out
}

func newMasker(values []string) *masker {
	var all []string
	for _, v := range values {
		if len(v) < hostrun.MinSecret {
			continue
		}
		all = append(all, forms(v)...)
	}
	if len(all) == 0 {
		return nil
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	all = slices.Compact(all)
	pairs := make([]string, 0, 2*len(all))
	for _, v := range all {
		pairs = append(pairs, v, "***")
	}
	return &masker{r: strings.NewReplacer(pairs...)}
}

// apply returns s blacked out, and whether anything was.
func (m *masker) apply(s string) (string, bool) {
	if m == nil {
		return s, false
	}
	out := m.r.Replace(s)
	return out, out != s
}

// stackSecretValues returns the values of the secret files of the stack in snap (environment
// files and files named for passwords and keys), decrypted, as the log of a job blacks them out.
// An error if one cannot be read: then old texts are not shown.
func (r *Registry) stackSecretValues(ctx context.Context, snap *repo.Snapshot, dir string) ([]string, error) {
	entries, err := snap.Tree(ctx, dir)
	if err != nil {
		return nil, err
	}
	var plain []secretFile
	total := int64(0)
	for _, e := range entries {
		rel := strings.TrimPrefix(e.Path, dir+"/")
		if !(protocol.EnvFile(rel) || stackfiles.Secret(rel)) || e.Type != "blob" {
			continue
		}
		if total += max(e.Size, 0); len(plain) == maxMaskSecretFiles || total > maxMaskSecretBytes {
			return nil, refuse(CodeDeployDecrypt, rel, errors.New("too many secret files"))
		}
		b, err := snap.ReadEntry(ctx, e)
		if err != nil {
			return nil, refuse(CodeDeployDecrypt, rel, err)
		}
		if secrets.Encrypted(b) {
			if r.o.Deploy.Plain == nil {
				return nil, refuse(CodeDeployDecrypt, rel, secrets.ErrNoKey)
			}
			if b, err = r.o.Deploy.Plain(ctx, b); err != nil {
				return nil, refuse(CodeDeployDecrypt, rel, err)
			}
		}
		plain = append(plain, secretFile{path: rel, data: b})
	}
	return secretValues(plain, false), nil
}

// envValuesAt reads the environment file p of snap by name, decrypted; none if it is missing.
func (r *Registry) envValuesAt(ctx context.Context, snap *repo.Snapshot, p string) (map[string]string, error) {
	env, err := snap.ReadFile(ctx, p)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return map[string]string{}, nil
	case err != nil:
		return nil, err
	case r.o.Adopt.EnvValues != nil:
		return r.o.Adopt.EnvValues(ctx, env)
	case secrets.Encrypted(env):
		return nil, secrets.ErrNoKey
	}
	return secrets.ParseEnv(env)
}

// historyMasker blacks out the values of the secret files the stack has now (at head) in the
// texts of the history.
func (r *Registry) historyMasker(ctx context.Context, host, stack string) (*masker, error) {
	head := r.o.Repo.Head()
	if head == nil {
		return nil, nil
	}
	values, err := r.stackSecretValues(ctx, head, host+"/"+stack)
	if err != nil {
		return nil, err
	}
	return newMasker(values), nil
}

// draftError is what the error of Compose for a draft may show: blacked out with the values of the
// secret files of its payload, and withheld (hidden) while it still holds maskWindow bytes of
// one of them, as a person chose the text around the values (D-188).
func draftError(text string, secretFiles []secretFile) (out string, hidden bool) {
	if text == "" || len(secretFiles) == 0 {
		return text, false
	}
	out, _ = newMasker(secretValues(secretFiles, false)).apply(text)
	windows := map[string]struct{}{}
	// A part of a value in a quoted form too: a value with a quote or a backslash in every few
	// bytes has no part of its raw form in its quoted one.
	for _, v := range secretValues(secretFiles, true) {
		for _, f := range forms(v) {
			for i := 0; i+maskWindow <= len(f); i++ {
				windows[f[i:i+maskWindow]] = struct{}{}
				if len(windows) > maxMaskWindows {
					return "", true
				}
			}
		}
	}
	for i := 0; i+maskWindow <= len(out); i++ {
		if _, ok := windows[out[i:i+maskWindow]]; ok {
			return "", true
		}
	}
	return out, false
}
