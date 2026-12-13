package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/rosdock/rosdock/internal/app"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// terminal reads a password without echo. It is nil when stdin is not a terminal.
type terminal func(prompt string) (string, error)

func stdinTerminal() terminal {
	fd := int(os.Stdin.Fd()) // #nosec G115 -- a file descriptor fits into int
	if !term.IsTerminal(fd) {
		return nil
	}
	return func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
}

// passwordHash implements "rosdock-server password-hash": it reads a password, twice
// without echo from a terminal or once from stdin, and prints its argon2id hash for
// ROSDOCK_AUTH_PASSWORD_HASH_FILE. The password itself is never printed.
func passwordHash(stdin io.Reader, stdout, stderr io.Writer, tty terminal) int {
	var pw string
	if tty != nil {
		first, err := tty("Password (at least 16 characters): ")
		if err != nil {
			fmt.Fprintln(stderr, "cannot read the password:", err)
			return app.ExitFailed
		}
		second, err := tty("Repeat the password: ")
		if err != nil {
			fmt.Fprintln(stderr, "cannot read the password:", err)
			return app.ExitFailed
		}
		if first != second {
			fmt.Fprintln(stderr, "The passwords differ. Nothing was created.")
			return app.ExitFailed
		}
		pw = first
	} else {
		line, err := readLine(stdin)
		if err != nil {
			fmt.Fprintln(stderr, "cannot read the password from stdin:", err)
			return app.ExitFailed
		}
		pw = line
	}
	if utf8.RuneCountInString(pw) < config.MinPasswordChars {
		fmt.Fprintf(stderr, "The password is shorter than %d characters. Nothing was created.\n", config.MinPasswordChars)
		return app.ExitFailed
	}
	if !utf8.ValidString(pw) {
		fmt.Fprintln(stderr, "The password is not valid UTF-8. Nothing was created.")
		return app.ExitFailed
	}
	fmt.Fprintln(stdout, auth.HashPassword(pw))
	return app.ExitOK
}

// readLine reads the first line of r, without its line break; at most 4 KiB.
func readLine(r io.Reader) (string, error) {
	br := bufio.NewReaderSize(io.LimitReader(r, 4<<10+2), 4<<10+2)
	b, err := br.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if len(b) > 4<<10+1 {
		return "", errors.New("longer than 4 KiB")
	}
	b = bytes.TrimSuffix(bytes.TrimSuffix(b, []byte("\n")), []byte("\r"))
	return string(b), nil
}

// totpSecret implements "rosdock-server totp-secret": the secret goes to stdout, so that
// "rosdock-server totp-secret > totp" writes only the secret into the file. Everything else
// goes to stderr: what the secret is for, the secret in groups of four to type into an
// authenticator app, a QR code of the otpauth:// address (only on a terminal) and the address.
func totpSecret(environ []string, stdout, stderr io.Writer) int {
	secret := auth.NewTOTPSecret()
	account := ""
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, config.HTTPUIURL+"="); ok {
			if _, host := config.HostOfURL(v); host != "" {
				account = host
			}
		}
	}
	if isTerminal(stdout) {
		fmt.Fprintln(stderr, "TOTP secret, to copy into ROSDOCK_AUTH_TOTP_SECRET, or better into a file with mode 0600 for ROSDOCK_AUTH_TOTP_SECRET_FILE:")
		fmt.Fprintln(stderr)
	}
	fmt.Fprintln(stdout, secret)
	if !isTerminal(stdout) {
		fmt.Fprintln(stderr, "The TOTP secret went to standard output; set ROSDOCK_AUTH_TOTP_SECRET_FILE to that file (mode 0600).")
	}
	address := auth.OTPAuthURL(secret, account)
	code := ""
	if isTerminal(stderr) {
		code, _ = qrText(address) // without a code the address and the key remain
	}
	fmt.Fprintln(stderr)
	if code != "" {
		fmt.Fprintln(stderr, "In the authenticator app, scan the code below, or add an account by hand with this key")
	} else {
		fmt.Fprintln(stderr, "In the authenticator app, add the otpauth:// address below, or an account by hand with this key")
	}
	fmt.Fprintln(stderr, "(time-based, 6 digits, 30 seconds):")
	fmt.Fprintln(stderr)
	fmt.Fprintln(stderr, "  "+groups(secret, 4))
	fmt.Fprintln(stderr)
	if code != "" {
		fmt.Fprint(stderr, code)
		fmt.Fprintln(stderr)
	}
	fmt.Fprintln(stderr, address)
	return app.ExitOK
}

// groups splits s into groups of n characters, separated by spaces.
func groups(s string, n int) string {
	var parts []string
	for len(s) > n {
		parts = append(parts, s[:n])
		s = s[n:]
	}
	return strings.Join(append(parts, s), " ")
}
