// Package secrets encrypts the .env files of the repository with sops and age (prompt 6.8,
// architecture 8.3, D-152): the age key of the server, who else can decrypt, and the calls of
// sops. Names stay readable, values are encrypted.
//
// Nothing here puts a plain value or a private key into a file, an argument, a log or an error:
// plain text and key reach sops only through its standard input, and what sops says on errors
// is dropped, because it quotes the content of the file.
package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"filippo.io/age"

	"github.com/rosdock/rosdock/internal/server/keys"
)

// KeyFile is the age key that rosdock creates, relative to the data directory.
const KeyFile = "keys/age.key"

const (
	maxKeyBytes   = 16 << 10
	maxIdentities = 16
)

// Sources of the key.
const (
	SourceFile     = "file"     // KeyFile in the data directory
	SourceVariable = "variable" // ROSDOCK_SECRETS_AGE_KEY or its _FILE variant
)

// Key is the private age key of the server: one or more identities.
type Key struct {
	text    string // the identities, one per line, as sops reads them
	own     string // recipient of the first post-quantum identity; "" if there is none
	classic bool   // a classic identity is among them (D-27, R-19)
	Source  string
}

// Own is the recipient rosdock encrypts to for itself; "" with only a classic identity, which
// can decrypt old files but never encrypt (D-27).
func (k *Key) Own() string { return k.own }

// Classic reports whether the key holds a classic identity.
func (k *Key) Classic() bool { return k.classic }

// Identities are the private lines of the key, for hiding them in logs.
func (k *Key) Identities() []string { return strings.Fields(k.text) }

// Text is the key as its owner backs it up. It belongs only on the terminal of the server.
func (k *Key) Text() string { return k.text }

// String keeps a key out of logs that print it by accident.
func (k *Key) String() string { return "age key (hidden)" }

// GoString does the same for %#v.
func (k *Key) GoString() string { return k.String() }

// ParseKey reads the text of an age key file: identities, one per line, empty lines and
// comments with "#". Its errors never quote the text.
func ParseKey(text string) (*Key, error) {
	if len(text) > maxKeyBytes {
		return nil, errors.New("the age key is too large")
	}
	k := &Key{}
	var ids []string
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(ids) >= maxIdentities {
			return nil, fmt.Errorf("the age key has more than %d identities", maxIdentities)
		}
		if id, err := age.ParseHybridIdentity(line); err == nil {
			if k.own == "" {
				k.own = id.Recipient().String()
			}
		} else if _, err := age.ParseX25519Identity(line); err == nil {
			k.classic = true
		} else {
			return nil, fmt.Errorf("line %d of the age key is no age identity (AGE-SECRET-KEY-PQ-1…)", i+1)
		}
		ids = append(ids, line)
	}
	if len(ids) == 0 {
		return nil, errors.New("the age key is empty")
	}
	k.text = strings.Join(ids, "\n") + "\n"
	return k, nil
}

// LoadKey returns the key of the server: value, if a variable sets it, or else the file in the
// data directory. It is nil if there is none.
func LoadKey(dataDir, value string) (*Key, error) {
	if value != "" {
		k, err := ParseKey(value)
		if err != nil {
			return nil, err
		}
		k.Source = SourceVariable
		return k, nil
	}
	b, err := keys.Read(dataDir, KeyFile, maxKeyBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	k, err := ParseKey(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", KeyFile, err)
	}
	k.Source = SourceFile
	return k, nil
}

// NewIdentity creates a post-quantum identity, the only kind rosdock creates (D-27).
func NewIdentity() (identity, recipient string, err error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return "", "", err
	}
	return id.String(), id.Recipient().String(), nil
}

// Errors of a recipient.
var (
	ErrRecipient = errors.New("secrets: not an age recipient")
	ErrClassic   = errors.New("secrets: a classic recipient is not safe against quantum computers")
)

// classicRecipient is the shape of a classic X25519 recipient: "age1" and 58 characters of
// Bech32 (32 bytes of key and the checksum). It only names the error: such a recipient is
// refused either way, so it is not decoded (age 1.4.0 deprecates ParseX25519Recipient and itself
// tells a classic recipient by its prefix alone).
var classicRecipient = regexp.MustCompile(`^age1[02-9ac-hj-np-z]{58}$`)

// CheckRecipient accepts only post-quantum recipients, age1pq1… (D-27, M-REPO-07).
func CheckRecipient(r string) error {
	switch {
	case strings.HasPrefix(r, "age1pq1"):
		if _, err := age.ParseHybridRecipient(r); err == nil {
			return nil
		}
		return ErrRecipient
	case classicRecipient.MatchString(r), strings.HasPrefix(r, "ssh-"):
		return ErrClassic
	}
	return ErrRecipient
}

// ID is a short name of a recipient, whose full text has about 2000 characters.
func ID(recipient string) string {
	sum := sha256.Sum256([]byte(recipient))
	return hex.EncodeToString(sum[:16])
}

// sortedSet returns the recipients sorted and once each.
func sortedSet(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
}
