// Package names validates names that reach rosdock from outside: from the UI, the API,
// the repository or an agent (threat model M-FS-02, prompt 5.6).
//
// Names are never normalised. A name that does not match exactly is refused, so that two
// spellings can never mean the same stack or agent.
package names

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalid is wrapped by every error of this package.
var ErrInvalid = errors.New("invalid name")

// ReservedStack is the stack name reserved for the agent itself (architecture 6.1).
const ReservedStack = "rosdock"

const (
	maxStackLen = 63
	maxAgentLen = 253
	maxLabelLen = 63
)

// Stack checks a stack name against ^[a-z0-9][a-z0-9_-]{0,62}$ and refuses the reserved
// name "rosdock". The error never contains the name that was checked.
func Stack(name string) error {
	if name == "" {
		return fmt.Errorf("%w: stack name is empty", ErrInvalid)
	}
	if len(name) > maxStackLen {
		return fmt.Errorf("%w: stack name is longer than %d characters", ErrInvalid, maxStackLen)
	}
	if !isLowerAlnum(name[0]) {
		return fmt.Errorf("%w: stack name must start with a-z or 0-9", ErrInvalid)
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !isLowerAlnum(c) && c != '_' && c != '-' {
			return fmt.Errorf("%w: stack name may contain only a-z, 0-9, '_' and '-'", ErrInvalid)
		}
	}
	if name == ReservedStack {
		return fmt.Errorf("%w: stack name %q is reserved", ErrInvalid, ReservedStack)
	}
	return nil
}

// Agent checks an agent name: a lowercase DNS name after RFC 1123, at most 253 characters,
// labels of 1 to 63 characters from a-z, 0-9 and '-', not starting or ending with '-', no
// trailing dot. The error never contains the name that was checked.
func Agent(name string) error {
	if name == "" {
		return fmt.Errorf("%w: agent name is empty", ErrInvalid)
	}
	if len(name) > maxAgentLen {
		return fmt.Errorf("%w: agent name is longer than %d characters", ErrInvalid, maxAgentLen)
	}
	start := 0
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '.' {
			c := name[i]
			if !isLowerAlnum(c) && c != '-' {
				return fmt.Errorf("%w: agent name may contain only a-z, 0-9, '-' and '.'", ErrInvalid)
			}
			continue
		}
		label := name[start:i]
		switch {
		case label == "":
			return fmt.Errorf("%w: agent name has an empty label", ErrInvalid)
		case len(label) > maxLabelLen:
			return fmt.Errorf("%w: agent name has a label longer than %d characters", ErrInvalid, maxLabelLen)
		case label[0] == '-' || label[len(label)-1] == '-':
			return fmt.Errorf("%w: a label of the agent name starts or ends with '-'", ErrInvalid)
		}
		start = i + 1
	}
	return nil
}

func isLowerAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// DNS reports whether n is a DNS name rosdock asks about (D-162): lower case, at most 253
// characters, at least two labels of 1 to 63 letters, digits, - and _, without the final dot.
func DNS(n string) bool {
	if len(n) == 0 || len(n) > maxAgentLen || !strings.Contains(n, ".") {
		return false
	}
	for l := range strings.SplitSeq(n, ".") {
		if l == "" || len(l) > maxLabelLen {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
