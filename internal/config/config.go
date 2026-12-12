// Package config reads rosdock's configuration from ROSDOCK_* environment variables
// (prompt 4.4, architecture 10).
//
// Every variable is described once in vars.go. Load checks the whole environment at start:
// unknown ROSDOCK_* variables, variables of the other program, invalid values and a secret
// set both directly and as _FILE abort the start, each with its own line. Rules that span
// several variables (rules.go) are checked in the same pass. A secret set directly only
// produces a warning.
package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Prefix is the prefix of every rosdock variable.
const Prefix = "ROSDOCK_"

// FileSuffix marks the variant of a secret that names a file holding the value.
const FileSuffix = "_FILE"

// MaxFileBytes is the largest file a _FILE variable may name.
const MaxFileBytes = 64 << 10

// Program is a set of rosdock programs.
type Program uint8

// The programs. A variable may belong to both.
const (
	Server Program = 1 << iota
	Agent
)

// Name returns the program name, for example "rosdock-server".
func (p Program) Name() string {
	switch p {
	case Server:
		return "rosdock-server"
	case Agent:
		return "rosdock-agent"
	case Server | Agent:
		return "rosdock-server, rosdock-agent"
	}
	return "unknown"
}

// Kind is the type of a variable's value.
type Kind uint8

// The kinds of values.
const (
	String Kind = iota
	Int
	Bool
	Enum
	URL
	CIDRList // comma-separated IP ranges; a single address counts as a range of one
	Dir      // absolute, clean path of a directory
	URLList  // comma-separated addresses, in order; Schemes as for URL
	File     // absolute, clean path of a readable regular file of at most MaxFileBytes
)

// Var describes one variable.
type Var struct {
	Name     string
	Area     string
	Kind     Kind
	Default  string // "" means: no default
	Required bool
	Secret   bool // has a _FILE variant; the value is never shown
	Programs Program
	Values   []string // Enum: allowed values, lowercase
	Min, Max int64    // Int: allowed range
	Schemes  []string // URL: allowed schemes
	// Check is an additional check of the value after the check of its kind. Its error must
	// not contain the value, because the value may be a secret.
	Check func(raw string) error
	// CheckFile checks the content of a File variable.
	CheckFile func(content []byte) error
	// FileMayVanish: the _FILE variant of this secret may name a file that does not exist;
	// the value is then unset with Source FileMissing. For the invite token, whose file may
	// be deleted once the agent is enrolled (prompt 5.4).
	FileMayVanish bool
	DescEN        string
	DescDE        string
}

// Source says where a value came from.
type Source uint8

// The sources of a value.
const (
	FromDefault Source = iota
	FromEnv
	FromFile
	Unset
	FileMissing // NAME_FILE is set, but its file does not exist (Var.FileMayVanish)
)

// Value is the effective value of one variable.
type Value struct {
	Var    Var
	Raw    string
	Source Source
	File   string // the file named by NAME_FILE, if Source is FromFile
}

// Notice is a warning about the configuration. The console gets Text; the UI translates
// Code with Params (prompt 8).
type Notice struct {
	Code   string
	Params map[string]string
	Text   string
}

// Config is the checked configuration of one program.
type Config struct {
	program Program
	order   []string // names in the order of the registry
	values  map[string]Value
	notices []Notice
}

// Error lists every problem found by Load, one per line.
type Error struct {
	Problems []string
}

func (e *Error) Error() string {
	return strings.Join(e.Problems, "\n")
}

// Load reads and checks the configuration of program from environ (in the form of
// os.Environ). readFile reads the files named by _FILE variables; nil means os.ReadFile with
// a size limit.
func Load(program Program, environ []string, readFile func(string) ([]byte, error)) (*Config, error) {
	return load(vars, program, environ, readFile)
}

func load(reg []Var, program Program, environ []string, readFile func(string) ([]byte, error)) (*Config, error) {
	if readFile == nil {
		readFile = readLimited
	}
	byName := make(map[string]Var, len(reg))
	for _, v := range reg {
		byName[v.Name] = v
	}

	env := map[string]string{}
	for _, kv := range environ {
		k, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, Prefix) {
			continue
		}
		if _, seen := env[k]; !seen { // like os.Getenv: the first one counts
			env[k] = val
		}
	}

	var problems []string
	cfg := &Config{program: program, values: map[string]Value{}}

	// Unknown names and names of the other program.
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v, known := byName[k]
		if !known {
			// NAME_FILE of a secret belongs to NAME.
			if b, ok := strings.CutSuffix(k, FileSuffix); ok {
				if bv, ok := byName[b]; ok && bv.Secret {
					v, known = bv, true
				}
			}
		}
		switch {
		case !known:
			msg := k + " is not a rosdock variable."
			if s := suggest(k, reg, program); s != "" {
				msg = fmt.Sprintf("%s is not a rosdock variable; did you mean %s?", k, s)
			}
			problems = append(problems, msg+" Remove it or fix the name.")
		case v.Programs&program == 0:
			problems = append(problems, fmt.Sprintf("%s is a setting of %s, not of %s. Remove it here.",
				k, v.Programs.Name(), program.Name()))
		}
	}

	for _, v := range reg {
		if v.Programs&program == 0 {
			continue
		}
		raw, direct := env[v.Name]
		filePath, viaFile := "", false
		if v.Secret {
			filePath, viaFile = env[v.Name+FileSuffix]
		}
		val := Value{Var: v}
		switch {
		case direct && viaFile:
			problems = append(problems, fmt.Sprintf("%s and %s%s are both set. Keep only %s%s.",
				v.Name, v.Name, FileSuffix, v.Name, FileSuffix))
			continue
		case viaFile:
			content, err := readSecretFile(filePath, readFile)
			if err != nil && v.FileMayVanish && errors.Is(err, fs.ErrNotExist) {
				val.Source, val.File = FileMissing, filePath
				cfg.values[v.Name] = val
				continue
			}
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s%s: %v", v.Name, FileSuffix, err))
				continue
			}
			val.Raw, val.Source, val.File = content, FromFile, filePath
		case direct:
			val.Raw, val.Source = raw, FromEnv
			if v.Secret {
				cfg.notices = append(cfg.notices, Notice{
					Code:   "config.secret_direct",
					Params: map[string]string{"name": v.Name},
					Text: fmt.Sprintf("%s is set directly; put the value into a file and set %s%s instead.",
						v.Name, v.Name, FileSuffix),
				})
			}
		case v.Default != "":
			val.Raw, val.Source = v.Default, FromDefault
		default:
			val.Source = Unset
			if v.Required {
				problems = append(problems, fmt.Sprintf("%s is required but not set.", v.Name))
			}
			cfg.values[v.Name] = val
			continue
		}
		if err := check(v, val.Raw); err == nil && v.Kind == File {
			if err := checkFileVar(v, val.Raw, readFile); err != nil {
				problems = append(problems, fmt.Sprintf("%s=%q is invalid: %v", v.Name, val.Raw, err))
				continue
			}
		} else if err != nil {
			if v.Secret {
				problems = append(problems, fmt.Sprintf("%s: invalid value: %v", v.Name, err))
			} else {
				problems = append(problems, fmt.Sprintf("%s=%q is invalid: %v", v.Name, val.Raw, err))
			}
			continue
		}
		cfg.values[v.Name] = val
	}
	for _, v := range reg {
		if _, ok := cfg.values[v.Name]; ok {
			cfg.order = append(cfg.order, v.Name)
		}
	}
	p, n := checkRules(cfg)
	problems = append(problems, p...)
	cfg.notices = append(cfg.notices, n...)

	if len(problems) > 0 {
		return nil, &Error{Problems: problems}
	}
	return cfg, nil
}

// Warnings returns the console lines of all notices, for example secrets set directly.
func (c *Config) Warnings() []string {
	out := make([]string, len(c.notices))
	for i, n := range c.notices {
		out[i] = n.Text
	}
	return out
}

// Notices returns the warnings about the configuration with code and parameters.
func (c *Config) Notices() []Notice {
	out := make([]Notice, len(c.notices))
	for i, n := range c.notices {
		n.Params = maps.Clone(n.Params)
		out[i] = n
	}
	return out
}

// Secrets returns the values of all secrets that are set, so that logging can hide them.
func (c *Config) Secrets() []string {
	var out []string
	for _, v := range c.values {
		if v.Var.Secret && v.Raw != "" {
			out = append(out, v.Raw)
		}
	}
	return out
}

// Values returns the effective value of every variable of the program, in the order of the
// documentation.
func (c *Config) Values() []Value {
	out := make([]Value, 0, len(c.order))
	for _, name := range c.order {
		out = append(out, c.values[name])
	}
	return out
}

// String returns the value of a String, Enum or URL variable.
func (c *Config) String(name string) string {
	return c.get(name).Raw
}

// Int returns the value of an Int variable. Every Int variable has a default or is
// required (TestNamingScheme), so a loaded Config always holds a checked number.
func (c *Config) Int(name string) int {
	v := c.get(name)
	if v.Var.Kind != Int {
		panic("config: " + name + " is not an Int variable")
	}
	n, err := strconv.Atoi(v.Raw)
	if err != nil {
		panic("config: " + name + " was checked but is not a number")
	}
	return n
}

// IsSet reports whether a variable has a value, from a default, the environment or a file.
func (c *Config) IsSet(name string) bool {
	s := c.get(name).Source
	return s != Unset && s != FileMissing
}

// Mentioned reports whether a variable is set in the environment at all, also as a _FILE
// variant whose file is gone (Source FileMissing).
func (c *Config) Mentioned(name string) bool {
	s := c.get(name).Source
	return s == FromEnv || s == FromFile || s == FileMissing
}

// URLs returns the addresses of a URLList variable in their order; nil if it is not set.
func (c *Config) URLs(name string) []string {
	v := c.get(name)
	if v.Var.Kind != URLList {
		panic("config: " + name + " is not a URLList variable")
	}
	if v.Source == Unset {
		return nil
	}
	return splitList(v.Raw)
}

// Prefixes returns the ranges of a CIDRList variable; nil if it is not set.
func (c *Config) Prefixes(name string) []netip.Prefix {
	v := c.get(name)
	if v.Var.Kind != CIDRList {
		panic("config: " + name + " is not a CIDRList variable")
	}
	if v.Source == Unset {
		return nil
	}
	out, err := parsePrefixes(v.Raw)
	if err != nil {
		panic("config: " + name + " was checked but is not a list of ranges")
	}
	return out
}

// Bool returns the value of a Bool variable.
func (c *Config) Bool(name string) bool {
	v := c.get(name)
	if v.Var.Kind != Bool {
		panic("config: " + name + " is not a Bool variable")
	}
	return v.Raw == "true"
}

func (c *Config) get(name string) Value {
	v, ok := c.values[name]
	if !ok {
		// A programming error: the variable does not exist or does not belong to this program.
		panic("config: " + name + " is not a variable of " + c.program.Name())
	}
	return v
}

// Print writes the effective configuration with its source, one variable per line.
// Secrets are shown as ***.
func (c *Config) Print(w io.Writer) error {
	for _, v := range c.Values() {
		shown := v.Raw
		if v.Var.Secret && v.Source != Unset {
			shown = "***"
		}
		var src string
		switch v.Source {
		case FromDefault:
			src = "default"
		case FromEnv:
			src = "variable"
		case FromFile:
			src = "file " + v.File
		case Unset:
			src = "not set"
		case FileMissing:
			src = "file " + v.File + " (missing)"
		}
		if _, err := fmt.Fprintf(w, "%s=%s\t(%s)\n", v.Var.Name, shown, src); err != nil {
			return err
		}
	}
	return nil
}

func check(v Var, raw string) error {
	if err := checkKind(v, raw); err != nil {
		return err
	}
	if v.Check != nil {
		return v.Check(raw)
	}
	return nil
}

func checkKind(v Var, raw string) error {
	if raw == "" {
		return errors.New("empty; remove the variable or set a value")
	}
	switch v.Kind {
	case String:
		return nil
	case Int:
		// Only plain decimal digits: no sign, no spaces, no 0x.
		for i := 0; i < len(raw); i++ {
			if raw[i] < '0' || raw[i] > '9' {
				return fmt.Errorf("must be a whole number from %d to %d", v.Min, v.Max)
			}
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < v.Min || n > v.Max {
			return fmt.Errorf("must be a whole number from %d to %d", v.Min, v.Max)
		}
	case Bool:
		if raw != "true" && raw != "false" {
			return errors.New("must be true or false")
		}
	case Enum:
		if !slices.Contains(v.Values, raw) {
			return fmt.Errorf("must be one of %s", strings.Join(v.Values, ", "))
		}
	case URL:
		return checkURL(v, raw)
	case CIDRList:
		_, err := parsePrefixes(raw)
		return err
	case Dir:
		if !path.IsAbs(raw) || path.Clean(raw) != raw || raw == "/" {
			return errors.New("must be an absolute, clean path other than /, for example /data")
		}
	case File:
		if !path.IsAbs(raw) || path.Clean(raw) != raw || strings.HasSuffix(raw, "/") {
			return errors.New("must be the absolute, clean path of a file, for example /run/secrets/ca.pem")
		}
	case URLList:
		items := splitList(raw)
		if len(items) > maxListItems {
			return fmt.Errorf("at most %d addresses", maxListItems)
		}
		seen := map[string]bool{}
		for _, item := range items {
			if item == "" {
				return errors.New("empty entry in the list")
			}
			if err := checkURL(v, item); err != nil {
				return fmt.Errorf("%q: %w", item, err)
			}
			if seen[item] {
				return fmt.Errorf("%q is listed twice", item)
			}
			seen[item] = true
		}
	}
	return nil
}

// maxListItems bounds lists of addresses.
const maxListItems = 16

// splitList splits a comma-separated list; spaces around entries are ignored (4.4 rule 4).
func splitList(raw string) []string {
	var out []string
	for item := range strings.SplitSeq(raw, ",") {
		out = append(out, strings.TrimSpace(item))
	}
	return out
}

// checkFileVar reads the file of a File variable and checks its content.
func checkFileVar(v Var, name string, readFile func(string) ([]byte, error)) error {
	b, err := readFile(name)
	if err != nil {
		return fmt.Errorf("cannot read the file: %w", err)
	}
	if v.CheckFile != nil {
		return v.CheckFile(b)
	}
	return nil
}

// parsePrefixes reads a comma-separated list of ranges (4.4 rule 4). Spaces are ignored. A
// single address is a range of one. Host bits must be zero, so that 10.0.0.1/8 is not
// silently read as 10.0.0.0/8.
func parsePrefixes(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for item := range strings.SplitSeq(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, errors.New("empty entry in the list")
		}
		var p netip.Prefix
		if strings.Contains(item, "/") {
			var err error
			if p, err = netip.ParsePrefix(item); err != nil {
				return nil, fmt.Errorf("%q is not an IP range such as 10.0.0.0/8", item)
			}
			if p.Masked() != p {
				return nil, fmt.Errorf("%q has host bits set; did you mean %s?", item, p.Masked())
			}
		} else {
			a, err := netip.ParseAddr(item)
			if err != nil || a.Zone() != "" {
				return nil, fmt.Errorf("%q is not an IP address or range", item)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is an IPv4 address written as IPv6; write it as IPv4", item)
		}
		out = append(out, p)
	}
	return out, nil
}

func checkURL(v Var, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("not a valid URL")
	}
	if !slices.Contains(v.Schemes, u.Scheme) {
		return fmt.Errorf("scheme must be one of %s", strings.Join(v.Schemes, ", "))
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return errors.New("must not contain a user, query or fragment")
	}
	if u.Scheme == "unix" {
		if u.Host != "" || !path.IsAbs(u.Path) || path.Clean(u.Path) != u.Path {
			return errors.New("must be unix:// followed by an absolute, clean path, for example unix:///var/run/docker.sock")
		}
	}
	return nil
}

func readSecretFile(name string, readFile func(string) ([]byte, error)) (string, error) {
	if !path.IsAbs(name) {
		return "", errors.New("must be an absolute path")
	}
	b, err := readFile(name)
	if err != nil {
		return "", fmt.Errorf("cannot read the file: %w", err)
	}
	s := string(b)
	// One trailing line break is part of the file, not of the value.
	if t, ok := strings.CutSuffix(s, "\n"); ok {
		s = strings.TrimSuffix(t, "\r")
	}
	if s == "" {
		return "", errors.New("the file is empty")
	}
	return s, nil
}

// readLimited reads a regular file of at most MaxFileBytes.
func readLimited(name string) ([]byte, error) {
	// Checked before opening: opening a FIFO would block the start.
	before, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := os.Open(name) // #nosec G304 -- the path comes from the operator's own _FILE variable
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || !os.SameFile(before, st) {
		return nil, errors.New("the file changed while it was opened")
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("larger than %d bytes", MaxFileBytes)
	}
	return b, nil
}

// suggest returns the valid name of program closest to name, or "" if none is close.
func suggest(name string, reg []Var, program Program) string {
	best, bestDist := "", -1
	for _, v := range reg {
		if v.Programs&program == 0 {
			continue
		}
		cands := []string{v.Name}
		if v.Secret {
			cands = append(cands, v.Name+FileSuffix)
		}
		for _, c := range cands {
			d := levenshtein(name, c)
			if bestDist < 0 || d < bestDist {
				best, bestDist = c, d
			}
		}
	}
	// Only suggest what looks like a typo, not any name at all.
	if bestDist >= 0 && bestDist <= max(3, len(name)/4) {
		return best
	}
	// A name without its area, such as ROSDOCK_PORT for ROSDOCK_HTTP_PORT: first a name that
	// is exactly the area plus the rest, then one that ends in it.
	tail := strings.TrimPrefix(name, Prefix)
	exact := ""
	for _, v := range reg {
		if v.Programs&program != 0 && tail != "" && v.Name == Prefix+v.Area+"_"+tail {
			if exact != "" {
				exact = "-"
				break
			}
			exact = v.Name
		}
	}
	if exact != "" && exact != "-" {
		return exact
	}
	match := ""
	for _, v := range reg {
		if v.Programs&program != 0 && tail != "" && strings.HasSuffix(v.Name, "_"+tail) {
			if match != "" {
				return "" // not unique
			}
			match = v.Name
		}
	}
	return match
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
