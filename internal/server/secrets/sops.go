package secrets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rosdock/rosdock/internal/execx"
)

const (
	sopsTimeout = 30 * time.Second
	// maxOutput fits the largest file of the repository; a longer answer is refused.
	maxOutput = 4 << 20
)

// Errors of a call of sops. sops' own messages quote the file, so they are never passed on.
var (
	ErrNoKey   = errors.New("secrets: the age key of rosdock cannot decrypt this file")
	ErrSops    = errors.New("secrets: sops failed")
	ErrMissing = errors.New("secrets: the sops program is missing")
)

// exitNoKey is the exit code of sops when no key fits.
const exitNoKey = 128

// Sops calls the sops program. Every call has a neutral configuration, so that no .sops.yaml
// decides anything, and an environment without any credentials (D-18, M-REPO-07).
type Sops struct {
	Path string // the program
	Home string // an empty directory: no key or configuration of sops is found there
	Tmp  string // for the encrypted input of a call
	Log  *slog.Logger
}

func (s *Sops) run(ctx context.Context, stdin io.Reader, env []string, args ...string) ([]byte, error) {
	res, err := execx.Run(ctx, s.Log, execx.Cmd{
		Path: s.Path, Args: append([]string{"--config", os.DevNull}, args...),
		Env: append([]string{"HOME=" + s.Home, "TMPDIR=" + s.Tmp}, env...),
		Dir: s.Tmp, Timeout: sopsTimeout, MaxOutput: maxOutput, Stdin: stdin,
	})
	var exit *exec.ExitError
	switch {
	case err == nil && res.Truncated:
		return nil, fmt.Errorf("%w: the answer is too long", ErrSops)
	case err == nil:
		return res.Stdout, nil
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission):
		return nil, ErrMissing
	case errors.As(err, &exit) && res.ExitCode == exitNoKey:
		return nil, ErrNoKey
	case errors.As(err, &exit):
		return nil, fmt.Errorf("%w: exit code %d", ErrSops, res.ExitCode)
	}
	return nil, fmt.Errorf("%w: %w", ErrSops, err)
}

var dotenv = []string{"--input-type", "dotenv", "--output-type", "dotenv"}

// withFile runs fn with a file that holds encrypted content.
func (s *Sops) withFile(encrypted []byte, fn func(name string) ([]byte, error)) ([]byte, error) {
	f, err := os.CreateTemp(s.Tmp, "sops-*.env") // 0600
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(encrypted); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return fn(f.Name())
}

// withKey runs sops with the key as its standard input. It is a file that exists only in
// memory: sops opens the key again for every recipient of a file, and a pipe is empty after the
// first time. Neither the arguments nor the environment nor a disk hold the key.
func (s *Sops) withKey(ctx context.Context, key *Key, args ...string) ([]byte, error) {
	fd, err := unix.MemfdCreate("age", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSops, err)
	}
	f := os.NewFile(uintptr(fd), "age")
	defer f.Close()
	if _, err := f.WriteString(key.text); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSops, err)
	}
	return s.run(ctx, f, []string{"SOPS_AGE_KEY_FILE=/dev/stdin"}, args...)
}

// Decrypt returns the plain content of an encrypted .env file. The metadata is checked before
// sops runs.
func (s *Sops) Decrypt(ctx context.Context, encrypted []byte, key *Key) ([]byte, error) {
	if _, err := ReadMeta(encrypted); err != nil {
		return nil, err
	}
	return s.withFile(encrypted, func(name string) ([]byte, error) {
		return s.withKey(ctx, key, slices.Concat([]string{"decrypt"}, dotenv, []string{"--", name})...)
	})
}

// checkRecipients refuses a list that would lock rosdock out or weaken the file.
func checkRecipients(list []string, key *Key) error {
	if key == nil || key.own == "" || !slices.Contains(list, key.own) {
		return errors.New("secrets: rosdock's own key is not among the recipients")
	}
	for _, r := range list {
		if err := CheckRecipient(r); err != nil {
			return err
		}
	}
	return nil
}

// Encrypt encrypts a plain .env file to the recipients. It decrypts the result again and
// compares, so that nothing enters the repository that is readable or cannot be read back.
func (s *Sops) Encrypt(ctx context.Context, plain []byte, key *Key, recipients []string) ([]byte, error) {
	recipients = sortedSet(recipients)
	if err := checkRecipients(recipients, key); err != nil {
		return nil, err
	}
	want, err := normalize(plain)
	if err != nil {
		return nil, err
	}
	out, err := s.run(ctx, bytes.NewReader(want), nil, slices.Concat([]string{"encrypt"}, dotenv,
		[]string{"--filename-override", "secrets.env", "--age", strings.Join(recipients, ",")})...)
	if err != nil {
		return nil, err
	}
	if err := check(out, recipients); err != nil {
		return nil, err
	}
	back, err := s.Decrypt(ctx, out, key)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(back, want) {
		return nil, &LineError{firstDifference(back, want), ReasonEscape}
	}
	return out, nil
}

// check makes sure that a result of sops has no readable value and the right recipients.
func check(out []byte, recipients []string) error {
	m, err := ReadMeta(out)
	if err != nil {
		return err
	}
	if m.Plain || !slices.Equal(m.Recipients, recipients) {
		return fmt.Errorf("%w: unexpected result", ErrSops)
	}
	return nil
}

func firstDifference(a, b []byte) int {
	x, y := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	for i := range x {
		if i >= len(y) || x[i] != y[i] {
			return i + 1
		}
	}
	return len(x)
}

// Rekey makes an encrypted file readable for exactly the recipients, with a new data key, so
// that one who was removed cannot read later changes.
func (s *Sops) Rekey(ctx context.Context, encrypted []byte, key *Key, recipients []string) ([]byte, error) {
	recipients = sortedSet(recipients)
	if err := checkRecipients(recipients, key); err != nil {
		return nil, err
	}
	m, err := ReadMeta(encrypted)
	if err != nil {
		return nil, err
	}
	without := func(list, other []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(r string) bool { return slices.Contains(other, r) })
	}
	args := slices.Concat([]string{"rotate"}, dotenv)
	if add := without(recipients, m.Recipients); len(add) > 0 {
		args = append(args, "--add-age", strings.Join(add, ","))
	}
	if rm := without(m.Recipients, recipients); len(rm) > 0 {
		args = append(args, "--rm-age", strings.Join(rm, ","))
	}
	out, err := s.withFile(encrypted, func(name string) ([]byte, error) {
		return s.withKey(ctx, key, append(args, "--", name)...)
	})
	if err != nil {
		return nil, err
	}
	got, err := ReadMeta(out)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(got.Recipients, recipients) || got.Plain != m.Plain {
		return nil, fmt.Errorf("%w: unexpected result", ErrSops)
	}
	return out, nil
}
