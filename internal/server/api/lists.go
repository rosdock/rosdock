package api

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Lists are filtered, sorted and cut into pages on the server (prompt 9).
const (
	defaultLimit = 100
	maxLimit     = 500
)

// CodeListInvalid is the error of an invalid list request.
const CodeListInvalid = "list.invalid"

// Page is one page of a list.
type Page[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"` // the items on all pages that match the filter
}

// listQuery is what every list request has: ?q= (text in the name, case ignored),
// ?sort= (a key, "-" before it for descending), ?offset= and ?limit=, and the filters of
// the list.
type listQuery struct {
	q      string // lowercase
	sort   string
	desc   bool
	offset int
	limit  int
	filter map[string]string
}

// parseList reads a list request. sorts are the keys of the list, the first is the
// default; filters are its further parameters. Anything else is refused.
func parseList(v url.Values, sorts []string, filters ...string) (listQuery, bool) {
	lq := listQuery{sort: sorts[0], limit: defaultLimit, filter: map[string]string{}}
	for k, vals := range v {
		if len(vals) != 1 || len(vals[0]) > maxFilterValue {
			return lq, false
		}
		val := vals[0]
		switch {
		case k == "q":
			lq.q = strings.ToLower(val)
		case k == "sort":
			s, desc := strings.CutPrefix(val, "-")
			if !slices.Contains(sorts, s) {
				return lq, false
			}
			lq.sort, lq.desc = s, desc
		case k == "offset":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return lq, false
			}
			lq.offset = n
		case k == "limit":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > maxLimit {
				return lq, false
			}
			lq.limit = n
		case slices.Contains(filters, k):
			lq.filter[k] = val
		default:
			return lq, false
		}
	}
	return lq, true
}

// matches reports whether one of texts contains the text filter.
func (lq listQuery) matches(texts ...string) bool {
	if lq.q == "" {
		return true
	}
	for _, t := range texts {
		if strings.Contains(strings.ToLower(t), lq.q) {
			return true
		}
	}
	return false
}

// flag reads a filter that is "true" or "false"; set is false without it.
func (lq listQuery) flag(name string) (value, set, ok bool) {
	switch lq.filter[name] {
	case "":
		return false, false, true
	case "true":
		return true, true, true
	case "false":
		return false, true, true
	}
	return false, false, false
}

// sortPage sorts items by the comparison of the requested key, then by name, and returns
// the requested page.
//
// A group, if given, orders first and is not turned round by a descending sort: the rows of
// one group stay together, sorted within it.
func sortPage[T any](items []T, lq listQuery, by map[string]func(a, b T) int, name func(T) string, group ...func(a, b T) int) Page[T] {
	cmpKey := by[lq.sort]
	slices.SortStableFunc(items, func(a, b T) int {
		for _, g := range group {
			if c := g(a, b); c != 0 {
				return c
			}
		}
		c := 0
		if cmpKey != nil {
			c = cmpKey(a, b)
		}
		if c == 0 {
			c = cmp.Compare(name(a), name(b))
		}
		if lq.desc {
			return -c
		}
		return c
	})
	total := len(items)
	start := min(lq.offset, total)
	end := min(start+lq.limit, total)
	out := items[start:end]
	if out == nil {
		out = []T{}
	}
	return Page[T]{Items: out, Total: total}
}
