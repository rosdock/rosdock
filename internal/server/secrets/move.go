package secrets

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

// Moving a password out of a file into the encrypted .env of its stack (architecture D-163).

// NameTakenError: the .env of the stack has the name with another value. Free is a name that
// is not taken.
type NameTakenError struct{ Free string }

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
		if !ok {
			return nil, &LineError{Line: n, Reason: ReasonLine}
		}
		name = strings.TrimSpace(strings.TrimPrefix(name, "export "))
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		out[name] = value
	}
	return out, nil
}

// AddToEnv returns the .env of a stack with NAME=value added, encrypted for the accepted
// recipients; cur is the file in the repository, nil if there is none. reused: the name is
// there with the same value already, and the file stays as it is. Only with a confirmed key: a
// value never goes into the repository readable.
func (s *Service) AddToEnv(ctx context.Context, cur []byte, name, value string) (out []byte, reused bool, err error) {
	if s.o.Mode != ModeEncrypted {
		return nil, false, ErrOff
	}
	k, list, err := s.ready(ctx)
	if err != nil {
		return nil, false, err
	}
	plain := cur
	if Encrypted(cur) {
		if plain, err = s.o.Sops.Decrypt(ctx, cur, k); err != nil {
			return nil, false, err
		}
	}
	values, err := envValues(plain)
	if err != nil {
		return nil, false, err
	}
	if v, ok := values[name]; ok {
		if v == value {
			if Encrypted(cur) {
				return cur, true, nil
			}
			out, err = s.o.Sops.Encrypt(ctx, plain, k, keysOf(list))
			return out, true, err
		}
		return nil, false, &NameTakenError{Free: freeName(name, values)}
	}
	next := bytes.TrimRight(plain, "\r\n")
	if len(next) > 0 {
		next = append(next, '\n')
	}
	next = append(next, name+"="+value+"\n"...)
	out, err = s.o.Sops.Encrypt(ctx, next, k, keysOf(list))
	return out, false, err
}

// freeName returns name_2, name_3 … whichever is not in values.
func freeName(name string, values map[string]string) string {
	for i := 2; ; i++ {
		n := name + "_" + strconv.Itoa(i)
		if _, ok := values[n]; !ok {
			return n
		}
	}
}
