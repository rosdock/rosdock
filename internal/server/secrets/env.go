package secrets

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/protocol"
)

// MustEncrypt reports whether a file of the repository has to be encrypted: an environment file
// as protocol.EnvFile tells, such as .env, _secrets.env and .env.production. Templates such as
// .env.example are not.
func MustEncrypt(p string) bool { return protocol.EnvFile(p) }

// Reasons why the lines of a file cannot be encrypted, translated by the UI.
const (
	ReasonLine   = "line"        // neither NAME=value nor a comment
	ReasonQuote  = "multiline"   // a quoted value that goes on in the next line
	ReasonName   = "name"        // a name sops keeps for itself or would leave readable
	ReasonBinary = "binary"      // not text
	ReasonEscape = "changed"     // sops would change the content
	plainSuffix  = "unencrypted" // names with this end stay readable in sops
)

// LineError says which line of a file stands in the way. It never quotes the line.
type LineError struct {
	Line   int
	Reason string
}

func (e *LineError) Error() string {
	return fmt.Sprintf("secrets: line %d cannot be encrypted: %s", e.Line, e.Reason)
}

var envName = regexp.MustCompile(`^(export[ \t]+)?[A-Za-z_][A-Za-z0-9_.-]*[ \t]*$`)

// normalize checks a plain .env file and returns it as sops gives it back: line ends of Unix,
// no empty lines. What sops would misread is refused, because the part of a line before "="
// stays readable: the second line of a quoted key would otherwise stand in the repository.
func normalize(b []byte) ([]byte, error) {
	if !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		return nil, &LineError{1, ReasonBinary}
	}
	var out strings.Builder
	text := strings.TrimPrefix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\ufeff")
	for i, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.ContainsRune(line, '\r') {
			return nil, &LineError{i + 1, ReasonLine}
		}
		if t := strings.TrimLeft(line, " \t"); strings.HasPrefix(t, "#") {
			out.WriteString(t + "\n")
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimLeft(name, " \t")
		if !ok || !envName.MatchString(name) {
			return nil, &LineError{i + 1, ReasonLine}
		}
		// "export NAME" is NAME for many readers of .env files; the check holds for the name alone.
		bare := strings.TrimSpace(name)
		if rest, ok := strings.CutPrefix(bare, "export"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			bare = strings.TrimSpace(rest)
		}
		lower := strings.ToLower(bare)
		if strings.HasPrefix(lower, "sops_") || strings.HasSuffix(lower, plainSuffix) {
			return nil, &LineError{i + 1, ReasonName}
		}
		if openQuote(value) {
			return nil, &LineError{i + 1, ReasonQuote}
		}
		if strings.Contains(value, `\n`) && strings.HasPrefix(strings.TrimSpace(value), "ENC[") {
			return nil, &LineError{i + 1, ReasonLine}
		}
		out.WriteString(name + "=" + value + "\n")
	}
	return []byte(out.String()), nil
}

// openQuote reports whether a value starts with a quote that the same line does not close.
func openQuote(value string) bool {
	v := strings.TrimLeft(value, " \t")
	if v == "" || (v[0] != '"' && v[0] != '\'') {
		return false
	}
	q := v[0]
	for i := 1; i < len(v); i++ {
		if v[i] == '\\' && q == '"' {
			i++
			continue
		}
		if v[i] == q {
			return false
		}
	}
	return true
}

// metaKey are the lines sops adds to an encrypted file that rosdock accepts: the data key for
// age recipients, the checksum and the version. Everything else is refused: a key in a cloud, a
// vault or PGP would make sops connect somewhere or run a program (D-18), and a rule about what
// stays readable is not covered by the checksum. Somebody who can write to the Git remote could
// set one that decrypting ignores and encrypting again follows, so that values would come out
// readable (D-154).
var metaKey = regexp.MustCompile(`^sops_(age__list_[0-9]+__map_(enc|recipient)|lastmodified|mac|version)$`)

// suffixKey is the one rule sops always writes. Only its default value is accepted, the one
// that the names checked by normalize never end with.
const suffixKey, suffixValue = "sops_unencrypted_suffix", "_" + plainSuffix

var metaRecipient = regexp.MustCompile(`^sops_age__list_[0-9]+__map_recipient$`)

// ErrForeign: the encrypted file or .sops.yaml names something other than age.
var ErrForeign = errors.New("secrets: encrypted with something other than age")

// Meta is what an encrypted file tells without decrypting it.
type Meta struct {
	Recipients []string // who can decrypt
	Plain      bool     // it holds readable values
}

// Encrypted reports whether the content was encrypted by sops, or claims to be.
func Encrypted(b []byte) bool {
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(strings.TrimLeft(line, " \t\ufeff"), "sops_") {
			return true
		}
	}
	return false
}

// isMeta reports whether a line of an encrypted file belongs to sops.
func isMeta(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimLeft(name, " \t\ufeff")), "sops_")
}

// Readable reports whether an encrypted file holds a readable value or comment, whatever its
// lines of sops say: also a file that rosdock refuses can show a password to everybody.
func Readable(b []byte) bool {
	for line := range strings.Lines(string(b)) {
		line = strings.TrimRight(line, "\r\n")
		name, value, ok := strings.Cut(line, "=")
		if isMeta(name) {
			continue
		}
		// A comment is encrypted as a whole: a readable one may hold an old password. So may a
		// line without "=", which sops would refuse.
		v, comment := strings.CutPrefix(strings.TrimSpace(line), "#")
		if !comment && ok {
			v = value
		}
		if v = strings.TrimSpace(v); v != "" && !strings.HasPrefix(v, "ENC[AES256_GCM,") {
			return true
		}
	}
	return false
}

// ReadMeta reads the lines of sops in an encrypted file; ErrForeign for anything but age and
// for rules about what stays readable.
func ReadMeta(b []byte) (Meta, error) {
	m := Meta{Plain: Readable(b)}
	mac := false
	for line := range strings.Lines(string(b)) {
		line = strings.TrimRight(line, "\r\n")
		name, value, _ := strings.Cut(line, "=")
		if !isMeta(name) {
			continue
		}
		known := metaKey.MatchString(name) || (name == suffixKey && value == suffixValue)
		if strings.TrimLeft(name, " \t\ufeff") != name || !known {
			return Meta{}, ErrForeign
		}
		mac = mac || name == "sops_mac"
		if metaRecipient.MatchString(name) {
			m.Recipients = append(m.Recipients, value)
		}
	}
	if !mac || len(m.Recipients) == 0 {
		return Meta{}, ErrForeign
	}
	m.Recipients = sortedSet(m.Recipients)
	return m, nil
}

// hasValues reports whether a plain file holds any value at all, also in a comment: a line that
// somebody switched off often still has its password.
func hasValues(b []byte) bool {
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		if line != "" && (!strings.HasPrefix(line, "#") || strings.Contains(line, "=")) {
			return true
		}
	}
	return false
}
