package logx

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

// Redacted replaces every hidden value.
const Redacted = "***"

// suspicious are parts of attribute names whose values are never printed (prompt 6.16:
// *password*, *secret*, *token*, *key*; plus cookies, Authorization headers and credentials).
var suspicious = []string{"password", "passwd", "secret", "token", "key", "authorization", "cookie", "credential"}

var (
	// user:password@ (or token@) in URLs, as in git remotes or proxy addresses. Up to the
	// last "@" before the path, so that an unencoded "@" in a password does not end it.
	urlUserinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s]+@`)
	// Bearer tokens, and everything after "Authorization:" up to the end of the line
	// (scheme and credentials, also multi-part ones such as Digest or AWS signatures).
	bearer        = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]+`)
	authorization = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)[^\r\n]+`)
)

// SuspiciousKey reports whether the value of an attribute with this name is hidden.
func SuspiciousKey(key string) bool {
	k := strings.ToLower(key)
	for _, s := range suspicious {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

type redactor struct {
	secrets []string
}

func (r redactor) str(s string) string {
	for _, sec := range r.secrets {
		if strings.Contains(s, sec) {
			s = strings.ReplaceAll(s, sec, Redacted)
		}
	}
	s = urlUserinfo.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = authorization.ReplaceAllString(s, "${1}"+Redacted)
	s = bearer.ReplaceAllString(s, "${1}"+Redacted)
	return s
}

func (r redactor) attr(a slog.Attr) slog.Attr {
	if SuspiciousKey(a.Key) {
		return slog.String(a.Key, Redacted)
	}
	return slog.Attr{Key: a.Key, Value: r.value(a.Value)}
}

func (r redactor) value(v slog.Value) slog.Value {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.StringValue(r.str(v.String()))
	case slog.KindGroup:
		in := v.Group()
		out := make([]slog.Attr, len(in))
		for i, a := range in {
			out[i] = r.attr(a)
		}
		return slog.GroupValue(out...)
	case slog.KindAny:
		// Errors, structs, maps, slices: printed as text, so that secrets inside them are
		// found as well.
		var s string
		switch x := v.Any().(type) {
		case error:
			s = x.Error()
		case fmt.Stringer:
			s = x.String()
		case []byte:
			s = string(x)
		default:
			s = fmt.Sprintf("%+v", x)
		}
		return slog.StringValue(r.str(s))
	default:
		// Numbers, booleans, durations, times: a secret could only match as a whole.
		if len(r.secrets) > 0 {
			s := v.String()
			for _, sec := range r.secrets {
				if strings.Contains(s, sec) {
					return slog.StringValue(Redacted)
				}
			}
		}
		return v
	}
}
