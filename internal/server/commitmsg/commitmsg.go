// Package commitmsg writes the commit messages of rosdock in the language of
// ROSDOCK_REPO_COMMIT_LANGUAGE, from the same translation files as the UI (prompt 6.2, 8).
//
// Messages under "commit" use only simple placeholders such as {agent}, no plural or select
// forms (D-53); scripts/check-i18n.mjs enforces this, so that the server needs no
// MessageFormat library. Values never contain secrets, only names (prompt 6.2).
package commitmsg

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// Fallback is the language used for a key that a language file lacks.
const Fallback = "en"

// Messages holds the commit messages of one language and of the fallback.
type Messages struct {
	lang     string
	msgs     map[string]string
	fallback map[string]string
}

// Languages returns the languages of the files in locales.
func Languages(locales fs.FS) ([]string, error) {
	files, err := fs.Glob(locales, "*.json")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(f, ".json"))
	}
	sort.Strings(out)
	return out, nil
}

// Load reads the messages of lang from locales. A language without a file is an error, so
// that a typo in ROSDOCK_REPO_COMMIT_LANGUAGE stops the start.
func Load(locales fs.FS, lang string) (*Messages, error) {
	fallback, err := load(locales, Fallback)
	if err != nil {
		return nil, err
	}
	m := &Messages{lang: lang, msgs: fallback, fallback: fallback}
	if lang != Fallback {
		if m.msgs, err = load(locales, lang); err != nil {
			langs, _ := Languages(locales)
			return nil, fmt.Errorf("there is no translation for %q; available: %s", lang, strings.Join(langs, ", "))
		}
	}
	return m, nil
}

func load(locales fs.FS, lang string) (map[string]string, error) {
	b, err := fs.ReadFile(locales, lang+".json")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Commit map[string]json.RawMessage `json:"commit"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s.json: %w", lang, err)
	}
	out := map[string]string{}
	if err := flatten("commit", doc.Commit, out); err != nil {
		return nil, fmt.Errorf("%s.json: %w", lang, err)
	}
	return out, nil
}

func flatten(prefix string, m map[string]json.RawMessage, out map[string]string) error {
	for k, raw := range m {
		key := prefix + "." + k
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			out[key] = s
			continue
		}
		var sub map[string]json.RawMessage
		if err := json.Unmarshal(raw, &sub); err != nil {
			return fmt.Errorf("%s: neither a text nor an object", key)
		}
		if err := flatten(key, sub, out); err != nil {
			return err
		}
	}
	return nil
}

// Lang returns the language of the messages.
func (m *Messages) Lang() string {
	return m.lang
}

// ErrMissing is returned for a key that no language has: a bug in rosdock.
var ErrMissing = errors.New("commitmsg: missing message")

// Format returns the message key with its placeholders filled in. A placeholder without a
// value stays as it is, so that a mistake is visible rather than silent. Values are put on
// one line.
func (m *Messages) Format(key string, params map[string]string) (string, error) {
	msg, ok := m.msgs[key]
	if !ok {
		if msg, ok = m.fallback[key]; !ok {
			return "", fmt.Errorf("%w: %s", ErrMissing, key)
		}
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(msg, '{')
		if i < 0 {
			b.WriteString(msg)
			break
		}
		j := strings.IndexByte(msg[i:], '}')
		if j < 0 {
			b.WriteString(msg)
			break
		}
		name := msg[i+1 : i+j]
		b.WriteString(msg[:i])
		if v, ok := params[name]; ok {
			b.WriteString(strings.Join(strings.Fields(v), " "))
		} else {
			b.WriteString(msg[i : i+j+1])
		}
		msg = msg[i+j+1:]
	}
	return b.String(), nil
}

// Must is Format for keys that exist: rosdock's own messages, checked by a test.
func (m *Messages) Must(key string, params map[string]string) string {
	s, err := m.Format(key, params)
	if err != nil {
		return key
	}
	return s
}
