package rosdockyml

import (
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/server/imageupd"
)

// Access says how a person gets to a host to update it by hand (D-145). rosdock uses none of
// it itself: it shows the command and the links. The zero value says nothing.
type Access struct {
	// SSH is an address such as root@192.168.1.5: the fixed update commands then start with ssh.
	SSH string `json:"ssh,omitempty" yaml:"ssh,omitempty"`
	// URL is a page that leads to a terminal of the host, such as one of MeshCentral.
	URL string `json:"url,omitempty" yaml:"url,omitempty"`
	// Command updates any stack of the host in place of the fixed command; {stack} becomes
	// the name of the stack.
	Command string `json:"command,omitempty" yaml:"command,omitempty"`
}

// The parts of Access that can be wrong; the UI shows each at its field.
var (
	ErrAccessURL     = errors.New("a link with http or https, without a user and a password, at most 2048 characters")
	ErrAccessCommand = errors.New("one line of at most 1024 characters")
)

// Check checks what is set.
func (a Access) Check() error {
	if a.SSH != "" {
		if _, err := ParseSSH(a.SSH); err != nil {
			return err
		}
	}
	if a.URL != "" && !imageupd.ValidLink(a.URL) {
		return ErrAccessURL
	}
	if a.Command != "" && !imageupd.ValidCommand(a.Command) {
		return ErrAccessCommand
	}
	return nil
}

// SetAccess returns the file of a host with its access set; an empty one takes the key out.
func SetAccess(data []byte, a Access) ([]byte, error) {
	if err := a.Check(); err != nil {
		return nil, err
	}
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	if a == (Access{}) && blank(data) {
		return data, nil
	}
	return checkedAgent(setKey(data, "access", a, a == (Access{})))
}

// CommandRules are the update commands of one's own: those of the global file and, for the
// stacks without one, those of the hosts (D-141, D-145).
func (c *Config) CommandRules() []imageupd.CommandRule {
	out := append([]imageupd.CommandRule(nil), c.UpdateCommands()...)
	for host, a := range c.Access {
		if a.Command != "" {
			out = append(out, imageupd.CommandRule{Host: host, EveryStack: true, Command: a.Command})
		}
	}
	return out
}

// ErrSSH: not an address for ssh that rosdock can put into a command.
var ErrSSH = errors.New("an address such as root@192.168.1.5, optionally with a port: root@192.168.1.5:2222")

// SSH is the address under which a person reaches a host by ssh (D-145).
type SSH struct {
	User string // "": as ssh itself decides
	Host string // a name, also one of ~/.ssh/config, or an IP address
	Port int    // 0: the usual one
}

var (
	sshUser = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9._-]{0,63}$`)
	sshHost = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]{0,251}[a-zA-Z0-9])?$`)
	// onlyNumbers looks like an IPv4 address; one that is none is a typing mistake.
	onlyNumbers = regexp.MustCompile(`^[0-9.]+$`)
)

// ParseSSH reads user@host:port; user and port may be missing, an IPv6 address with a port
// stands in brackets. Nothing that a shell or ssh would read as more than an address passes.
func ParseSSH(s string) (SSH, error) {
	var a SSH
	user, rest, ok := strings.Cut(s, "@")
	if !ok {
		rest = s
	} else if a.User = user; !sshUser.MatchString(user) {
		return SSH{}, ErrSSH
	}
	if ip, err := netip.ParseAddr(rest); err == nil && ip.Zone() == "" {
		a.Host = rest
		return a, nil
	}
	host, port := rest, ""
	if inner, after, ok := strings.Cut(strings.TrimPrefix(rest, "["), "]"); ok && strings.HasPrefix(rest, "[") {
		ip, err := netip.ParseAddr(inner)
		if err != nil || !ip.Is6() || ip.Zone() != "" || after != "" && !strings.HasPrefix(after, ":") {
			return SSH{}, ErrSSH
		}
		host, port = inner, after
	} else {
		if i := strings.IndexByte(rest, ':'); i >= 0 {
			host, port = rest[:i], rest[i:]
		}
		if _, err := netip.ParseAddr(host); err != nil && (!sshHost.MatchString(host) || onlyNumbers.MatchString(host)) {
			return SSH{}, ErrSSH
		}
	}
	a.Host = host
	if port != "" {
		n, err := strconv.ParseUint(port[1:], 10, 16)
		if err != nil || n == 0 || port[1] == '0' {
			return SSH{}, ErrSSH
		}
		a.Port = int(n)
	}
	return a, nil
}

// readInQuotes are the characters that a shell reads within double quotes: those of sh, cmd.exe
// and PowerShell, for which the typographic double quotes end the text as well.
const readInQuotes = "\"$`\\!%\u201c\u201d\u201e"

// Command is the line for a terminal of the person that runs command on the host. Double
// quotes are the only ones that sh, cmd.exe and PowerShell have in common. A command with a
// character that one of them reads within these gets no line (false): nothing would keep every
// shell from running a part of it on the computer of the person.
func (a SSH) Command(command string) (string, bool) {
	if strings.ContainsAny(command, readInQuotes) {
		return "", false
	}
	to := a.Host
	if a.User != "" {
		to = a.User + "@" + to
	}
	if a.Port != 0 {
		to = "-p " + strconv.Itoa(a.Port) + " " + to
	}
	return "ssh " + to + ` "` + command + `"`, true
}

// URL is the link that opens the program registered for ssh on the computer of the person.
func (a SSH) URL() string {
	u := a.Host
	if strings.Contains(u, ":") {
		u = "[" + u + "]"
	}
	if a.User != "" {
		u = a.User + "@" + u
	}
	if a.Port != 0 {
		u += ":" + strconv.Itoa(a.Port)
	}
	return "ssh://" + u
}
