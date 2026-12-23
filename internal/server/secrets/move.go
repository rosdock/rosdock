package secrets

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/server/secretmove"
)

// ErrValue: a name or value that cannot stand in the .env as it is (secretmove.ValidName and Movable).
var ErrValue = errors.New("secrets: this name or value cannot go into the .env")

// Moving a password out of a file into the encrypted .env of its stack (architecture D-163).

// NameTakenError: the .env of the stack has the name with another value. Free is a name that
// is not taken.
type NameTakenError struct{ Name, Free string }

func (e *NameTakenError) Error() string {
	return "secrets: the name has another value in the .env file; free: " + e.Free
}

// EnvValues decrypts a .env file of the repository and returns its values by name. A plain one
// (ROSDOCK_SECRETS_REPO_MODE=plaintext) is read as it is.
func (s *Service) EnvValues(ctx context.Context, b []byte) (map[string]string, error) {
	plain := b
	if Encrypted(b) {
		k := s.currentKey()
		if k == nil {
			return nil, ErrNoKey
		}
		var err error
		if plain, err = s.o.Sops.Decrypt(ctx, b, k); err != nil {
			return nil, err
		}
	}
	return envValues(plain)
}

// Plain returns a file of the repository decrypted, for a deploy (architecture 5.9): only in
// memory, never on a disk (D-20). A plain one (ROSDOCK_SECRETS_REPO_MODE=plaintext) comes back
// as it is.
func (s *Service) Plain(ctx context.Context, b []byte) ([]byte, error) {
	if !Encrypted(b) {
		return b, nil
	}
	k := s.currentKey()
	if k == nil {
		return nil, ErrNoKey
	}
	return s.o.Sops.Decrypt(ctx, b, k)
}

// ParseEnv reads the values of a decrypted .env by name, as Compose reads them.
func ParseEnv(plain []byte) (map[string]string, error) { return envValues(plain) }

// envValues reads NAME=value lines, with "export" and quotes as Compose reads them. A line that
// is neither is a LineError with ReasonLine.
func envValues(plain []byte) (map[string]string, error) {
	out := map[string]string{}
	n := 0
	for line := range strings.SplitSeq(strings.ReplaceAll(string(plain), "\r\n", "\n"), "\n") {
		n++
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		name, value, ok := strings.Cut(t, "=")
		name = strings.TrimSpace(name)
		if !ok || !envName.MatchString(name) {
			// Such as NAME: value, which Compose reads as NAME.
			return nil, &LineError{Line: n, Reason: ReasonLine}
		}
		if rest, ok := strings.CutPrefix(name, "export"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			name = strings.TrimSpace(rest)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		out[name] = value
	}
	return out, nil
}

// AddToEnv returns the .env of a stack with the values added as NAME=value, encrypted for the
// accepted recipients; cur is the file in the repository, nil if there is none. A name that is
// there with the same value already stays as it is; with another value the call is refused. One
// decryption and one encryption for all values. Only with a confirmed key: a value never goes into
// the repository readable.
func (s *Service) AddToEnv(ctx context.Context, cur []byte, add map[string]string) ([]byte, error) {
	if s.o.Mode != ModeEncrypted {
		return nil, ErrOff
	}
	for n, v := range add {
		if !secretmove.ValidName(n) || !secretmove.Movable(v) {
			return nil, ErrValue
		}
	}
	k, list, err := s.ready(ctx)
	if err != nil {
		return nil, err
	}
	plain := cur
	if Encrypted(cur) {
		if plain, err = s.o.Sops.Decrypt(ctx, cur, k); err != nil {
			return nil, err
		}
	}
	values, err := envValues(plain)
	if err != nil {
		return nil, err
	}
	next := bytes.TrimRight(plain, "\r\n")
	if len(next) > 0 {
		next = append(next, '\n')
	}
	added := false
	for _, n := range slices.Sorted(maps.Keys(add)) {
		if v, ok := values[n]; ok {
			if v != add[n] {
				return nil, &NameTakenError{Name: n, Free: freeName(n, values, add)}
			}
			continue
		}
		next, added = append(next, n+"="+add[n]+"\n"...), true
	}
	if !added && Encrypted(cur) {
		return cur, nil
	}
	if !added {
		next = plain
	}
	return s.o.Sops.Encrypt(ctx, next, k, keysOf(list))
}

// freeName returns name_2, name_3 … whichever is neither in values nor in add.
func freeName(name string, values, add map[string]string) string {
	for i := 2; ; i++ {
		n := name + "_" + strconv.Itoa(i)
		_, there := values[n]
		_, coming := add[n]
		if !there && !coming {
			return n
		}
	}
}
