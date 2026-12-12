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
// "rosdock-server totp-secret > totp" writes only the secret into the file; the otpauth://
// address for the authenticator app goes to stderr.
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
	fmt.Fprintln(stdout, secret)
	fmt.Fprintln(stderr, "Add this address to your authenticator app (or type in the secret):")
	fmt.Fprintln(stderr, auth.OTPAuthURL(secret, account))
	fmt.Fprintln(stderr, "Put the secret into a file with mode 0600 and set ROSDOCK_AUTH_TOTP_SECRET_FILE to it.")
	return app.ExitOK
}
