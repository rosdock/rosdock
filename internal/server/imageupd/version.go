package imageupd

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// MaxPatternLen is the longest tag pattern from the label rosdock.update.tags. Go's regexp
// runs in linear time, so a pattern cannot stall the server (D-75); the limit only keeps
// stored values small.
const MaxPatternLen = 128

var (
	digitsRE  = regexp.MustCompile(`[0-9]+`)
	plainRE   = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+)*`)
	hexOnlyRE = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// version is a tag split into the text between its numbers and the numbers themselves:
// "6.10-24.10_beta" has the text "", ".", "-", ".", "_beta" and the numbers 6, 10, 24, 10.
// Numbers are kept as decimal strings without leading zeros, so that any length compares.
type version struct {
	text []string
	nums []string
}

// parseVersion returns the version of a tag, or false for a tag that is no version:
// one that does not start with a digit (or "v" and a digit), such as latest or stable, and
// a commit hash.
func parseVersion(tag string) (version, bool) {
	if !(len(tag) > 0 && isDigit(tag[0]) || len(tag) > 1 && tag[0] == 'v' && isDigit(tag[1])) {
		return version{}, false
	}
	if hexOnlyRE.MatchString(tag) && strings.ContainsAny(tag, "abcdef") {
		return version{}, false
	}
	var v version
	last := 0
	for _, m := range digitsRE.FindAllStringIndex(tag, -1) {
		v.text = append(v.text, tag[last:m[0]])
		v.nums = append(v.nums, trimZeros(tag[m[0]:m[1]]))
		last = m[1]
	}
	v.text = append(v.text, tag[last:])
	return v, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func trimZeros(n string) string {
	n = strings.TrimLeft(n, "0")
	if n == "" {
		return "0"
	}
	return n
}

// cmpNum compares two decimal strings without leading zeros.
func cmpNum(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}

// cmpNums compares number lists one by one; a list that is the start of the other is smaller.
func cmpNums(a, b []string) int {
	for i := range min(len(a), len(b)) {
		if c := cmpNum(a[i], b[i]); c != 0 {
			return c
		}
	}
	return len(a) - len(b)
}

// numbersOf is every number in a tag, in order ("2025.12.0-rc1" gives 2025, 12, 0, 1).
func numbersOf(tag string) []string {
	var out []string
	for _, n := range digitsRE.FindAllString(tag, -1) {
		out = append(out, trimZeros(n))
	}
	return out
}

// CompilePattern checks a pattern from the label rosdock.update.tags. It must match a whole
// tag. An empty, too long or invalid pattern gives false.
func CompilePattern(p string) (*regexp.Regexp, bool) {
	if p == "" || len(p) > MaxPatternLen {
		return nil, false
	}
	// The pattern must compile on its own: then its groups are balanced, and "a)|(b" cannot
	// close the group around it and lift the anchors (found by the AI review).
	if _, err := regexp.Compile(p); err != nil {
		return nil, false
	}
	rx, err := regexp.Compile(`^(?:` + p + `)$`)
	if err != nil {
		return nil, false
	}
	return rx, true
}

// NewerTag returns the highest tag that is newer than current, or "".
//
// Without a pattern, a tag counts only if it is built the same way: the same text before,
// between and after the numbers and as many numbers ("1.27-alpine" is followed by "1.28-alpine", not by
// "1.28"); the numbers are compared one by one. With a pattern (label rosdock.update.tags),
// the tags that match it are compared by all their numbers; an invalid pattern finds
// nothing rather than falling back.
func NewerTag(current string, tags []string, pattern string) string {
	if pattern != "" {
		rx, ok := CompilePattern(pattern)
		if !ok {
			return ""
		}
		best, bestNums := "", []string(nil)
		for _, t := range tags {
			if !rx.MatchString(t) {
				continue
			}
			if n := numbersOf(t); best == "" || cmpNums(n, bestNums) > 0 {
				best, bestNums = t, n
			}
		}
		if best != "" && cmpNums(bestNums, numbersOf(current)) > 0 {
			return best
		}
		return ""
	}
	cur, ok := parseVersion(current)
	if !ok {
		return ""
	}
	best, bestNums := "", cur.nums
	for _, t := range tags {
		v, ok := parseVersion(t)
		if ok && slices.Equal(v.text, cur.text) && cmpNums(v.nums, bestNums) > 0 {
			best, bestNums = t, v.nums
		}
	}
	return best
}

// PreChannels are tags that point to pre-releases (n8n: beta and next). If one of them
// points to the tag found, its whole line (3.5.x) is a pre-release, older tags in it too.
var PreChannels = []string{"beta", "next", "rc", "canary", "preview", "edge", "unstable", "testing"}

// line is the line of a version tag: its text and all numbers but the last ("3.5.3" is in
// line 3.5). A tag with fewer than three numbers has no line (""): the line of "1.28" would be
// the whole major version 1, and a container on 1.27 would count as running on the line of
// a beta 1.28 (found by the AI review). Such a pre-release drops only its own tag.
func line(tag string) string {
	v, ok := parseVersion(tag)
	if !ok || len(v.nums) < 3 {
		return ""
	}
	return strings.Join(v.text, "\x00") + "\x01" + strings.Join(v.nums[:len(v.nums)-1], ".")
}

// plain is the tag without its suffix when the numbers stay the same ("3.5.3-debian" gives
// "3.5.3"), else the tag itself. Channel tags mostly point to the plain form.
func plain(tag string) string {
	m := plainRE.FindString(tag)
	v, ok := parseVersion(tag)
	if m == "" || !ok {
		return tag
	}
	if p, ok := parseVersion(m); ok && slices.Equal(p.nums, v.nums) {
		return m
	}
	return tag
}

// DigestFunc returns the digest a tag points to in the registry.
type DigestFunc func(ctx context.Context, tag string) (string, error)

// stableTries is how many pre-release lines are skipped before nothing is offered.
const stableTries = 3

// StableNewer is NewerTag without pre-release lines. If the repository has channel tags
// for pre-releases, the tag found is compared with them by digest; if one matches, its line
// is dropped and the next tag is checked. If the container itself runs on that line, the
// line stays: whoever runs a beta gets beta updates. It asks only for digests (HEAD
// requests, which Docker Hub does not count as pulls), and only when such channel tags exist.
// An error of the registry for the tag found or for a channel tag is returned; a channel tag
// that is listed but not found is skipped.
func StableNewer(ctx context.Context, digest DigestFunc, current string, tags []string) (string, error) {
	cand := NewerTag(current, tags, "")
	var chans []string
	for _, c := range PreChannels {
		if slices.Contains(tags, c) {
			chans = append(chans, c)
		}
	}
	if cand == "" || len(chans) == 0 {
		return cand, nil
	}
	pre := map[string]bool{}
	for _, c := range chans {
		d, err := digest(ctx, c)
		switch {
		case err == nil:
			pre[d] = true
		case ctx.Err() != nil:
			return "", ctx.Err()
		case ErrorCode(err) != ErrNotFound:
			// Without the channel a beta could pass as stable: no answer rather than a wrong
			// one; the last result stays (found by the AI review).
			return "", err
		}
	}
	if len(pre) == 0 {
		return cand, nil
	}
	own := line(current)
	for range stableTries {
		if cand == "" {
			return "", nil
		}
		ask := cand
		if p := plain(cand); slices.Contains(tags, p) {
			ask = p
		}
		d, err := digest(ctx, ask)
		if err != nil {
			return "", err
		}
		if !pre[d] {
			return cand, nil
		}
		l := line(cand)
		if l != "" && l == own {
			return cand, nil
		}
		tags = slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return t == cand || l != "" && line(t) == l })
		cand = NewerTag(current, tags, "")
	}
	return "", nil // after several pre-release lines, rather nothing than a beta
}
