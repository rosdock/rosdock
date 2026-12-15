package routes

import (
	"strings"
)

// Reading a Caddyfile from the repository (6.15): sites with their addresses and the
// directives of the subset. Snippets are expanded with import; an import of a file is not
// evaluated.

type cnode struct {
	tokens   []string
	children []*cnode
	block    bool
}

// caddyLines splits a Caddyfile into logical lines of tokens. Quotes keep spaces; "#" at the
// start of a token starts a comment; a backslash at the end of a line continues it.
func caddyLines(src string) [][]string {
	var out [][]string
	var line []string
	var tok strings.Builder
	inTok, quote := false, rune(0)
	flush := func() {
		if inTok {
			line = append(line, tok.String())
			tok.Reset()
			inTok = false
		}
	}
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\\\n", " ")
	comment := false
	for _, r := range src + "\n" {
		switch {
		case comment && r != '\n':
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				tok.WriteRune(r)
			}
		case r == '"' || r == '`':
			quote, inTok = r, true
		case r == '#' && !inTok:
			comment = true
		case r == '\n':
			comment = false
			flush()
			if len(line) > 0 {
				out = append(out, line)
				line = nil
			}
		case r == ' ' || r == '\t' || r == '\r':
			flush()
		default:
			tok.WriteRune(r)
			inTok = true
		}
	}
	return out
}

// caddyTree builds the block structure: a line ending in "{" opens a block, "}" closes it.
func caddyTree(lines [][]string) []*cnode {
	root := &cnode{block: true}
	stack := []*cnode{root}
	for _, l := range lines {
		cur := stack[len(stack)-1]
		for len(l) > 0 && l[0] == "}" { // "} else" does not exist in Caddy; "}" may share a line
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
				cur = stack[len(stack)-1]
			}
			l = l[1:]
		}
		if len(l) == 0 {
			continue
		}
		if l[len(l)-1] == "{" {
			n := &cnode{tokens: l[:len(l)-1], block: true}
			cur.children = append(cur.children, n)
			stack = append(stack, n)
			continue
		}
		if l[len(l)-1] == "}" && len(l) > 1 && strings.HasSuffix(strings.Join(l, " "), "{ }") { // "name { }"
			cur.children = append(cur.children, &cnode{tokens: l[:len(l)-2], block: true})
			continue
		}
		cur.children = append(cur.children, &cnode{tokens: l})
	}
	return root.children
}

// parseCaddyfile returns the sites of a Caddyfile.
func parseCaddyfile(src, file string) []caddySite {
	nodes := caddyTree(caddyLines(src))
	snippets := map[string][]*cnode{}
	for _, n := range nodes {
		if n.block && len(n.tokens) == 1 && strings.HasPrefix(n.tokens[0], "(") && strings.HasSuffix(n.tokens[0], ")") {
			snippets[strings.Trim(n.tokens[0], "()")] = n.children
		}
	}
	var out []caddySite
	for _, n := range nodes {
		if !n.block || len(n.tokens) == 0 || strings.HasPrefix(n.tokens[0], "(") {
			continue // global options, snippets
		}
		s := caddySite{addresses: splitAddresses(strings.Join(n.tokens, " ")), file: file}
		budget := maxExpanded // one budget for the whole site, all its handle blocks included
		children := expand(n.children, snippets, &budget)
		matchers := map[string]string{}
		for _, c := range children {
			if len(c.tokens) > 0 && strings.HasPrefix(c.tokens[0], "@") {
				matchers[c.tokens[0]] = strings.Join(c.tokens[1:], " ") + " " + flat(c)
			}
		}
		s.walk(children, matchers, snippets, 0, &budget)
		out = append(out, s)
	}
	return out
}

// maxExpanded bounds the lines that imports of snippets may produce in one site: a snippet that
// imports itself many times would otherwise grow exponentially (found by FuzzParsers).
const maxExpanded = 10_000

// expand replaces "import <snippet>" by the snippet's lines; an import of a file, and imports
// beyond the depth or the budget, stay and are reported as not evaluated.
func expand(ns []*cnode, snippets map[string][]*cnode, budget *int) []*cnode {
	return expandBudget(ns, snippets, 0, budget)
}

func expandBudget(ns []*cnode, snippets map[string][]*cnode, depth int, budget *int) []*cnode {
	var out []*cnode
	for _, n := range ns {
		if *budget <= 0 {
			out = append(out, &cnode{tokens: []string{"import-file"}})
			break
		}
		*budget--
		if !n.block && len(n.tokens) >= 2 && n.tokens[0] == "import" {
			if sn, ok := snippets[n.tokens[1]]; ok && depth < 4 {
				out = append(out, expandBudget(sn, snippets, depth+1, budget)...)
				continue
			}
			out = append(out, &cnode{tokens: []string{"import-file"}})
			continue
		}
		out = append(out, n)
	}
	return out
}

// flat joins every token below a node, to search a subtree.
func flat(n *cnode) string {
	var b strings.Builder
	flatTo(&b, n)
	return b.String()
}

// flatTo writes the tokens below n into b; one builder for the whole subtree keeps the work linear.
func flatTo(b *strings.Builder, n *cnode) {
	for _, c := range n.children {
		b.WriteString(" " + strings.Join(c.tokens, " "))
		flatTo(b, c)
	}
}

// maxWalkDepth bounds the handle and route blocks without a matcher that walk enters. Each
// level expands the snippets again, so a snippet that imports itself inside a handle would
// otherwise recurse without end.
const maxWalkDepth = 4

// walk reads the directives at the top of a site; handle and route without a matcher count as
// the top, with one their protections are not evaluated.
func (s *caddySite) walk(children []*cnode, matchers map[string]string, snippets map[string][]*cnode, depth int, budget *int) {
	for _, c := range children {
		if len(c.tokens) == 0 {
			continue
		}
		name := c.tokens[0]
		switch {
		case strings.HasPrefix(name, "@"):
			continue
		case !c.block:
			s.directive(c.tokens, matchers)
		case name == "handle" || name == "handle_path" || name == "route":
			if depth >= maxWalkDepth {
				s.unknown = append(s.unknown, name) // a snippet that imports itself: not evaluated
				continue
			}
			sub := expand(c.children, snippets, budget)
			if len(c.tokens) == 1 {
				s.walk(sub, matchers, snippets, depth+1, budget)
				continue
			}
			for _, x := range sub {
				if len(x.tokens) > 0 && x.tokens[0] == "reverse_proxy" && s.upstream == "" {
					s.upstream = strings.Join(x.tokens[1:], " ")
				}
			}
			if f := flat(&cnode{children: sub}); strings.Contains(f, "forward_auth") || strings.Contains(f, "basic") {
				s.unknown = append(s.unknown, name)
			}
		case name == "forward_auth":
			s.directive(c.tokens, matchers)
			for _, x := range c.children {
				if len(x.tokens) == 2 && x.tokens[0] == "uri" {
					s.forward += " " + x.tokens[1]
				}
			}
		case name == "reverse_proxy" || name == "basic_auth" || name == "basicauth":
			s.directive(c.tokens, matchers)
			if name == "reverse_proxy" && s.upstream == "" {
				for _, x := range c.children {
					if len(x.tokens) > 1 && x.tokens[0] == "to" {
						s.upstream = x.tokens[1]
					}
				}
			}
		default:
			s.directive(c.tokens, matchers)
		}
	}
}

// caddyfile reads the Caddyfile of a Caddy container from the repository: the file of
// --config, else /etc/caddy/Caddyfile (D-116).
func (h *host) caddyfile(p *proxyState) []caddySite {
	where := "/etc/caddy/Caddyfile"
	explicit := false
	args := append(append([]string{}, p.c.Entrypoint...), p.c.Cmd...)
	for i, a := range args {
		switch {
		case a == "--config" && i+1 < len(args):
			where, explicit = args[i+1], true
		case strings.HasPrefix(a, "--config="):
			where, explicit = strings.TrimPrefix(a, "--config="), true
		}
	}
	files, st := h.readFiles(p.c, where)
	if st.Note == NoteMissing && !explicit && st.Path == "" {
		return nil // no Caddyfile mounted: caddy-docker-proxy works with labels alone
	}
	if st.Read && strings.HasSuffix(where, ".json") {
		st.Read, st.Note = false, NoteUnsupported
	}
	p.Files = append(p.Files, st)
	if !st.Read {
		return nil
	}
	return parseCaddyfile(string(files[st.Path]), st.Path)
}
