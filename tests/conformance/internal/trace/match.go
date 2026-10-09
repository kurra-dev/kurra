package trace

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Matcher selects events. Zero fields match anything.
type Matcher struct {
	method string
	path   string // glob: * within a segment, ** across segments
	host   string
	status int
	cache  string
}

// Req matches any method on a path glob.
func Req(path string) Matcher { return Matcher{path: path} }

// GET matches GET requests on a path glob.
func GET(path string) Matcher { return Matcher{method: http.MethodGet, path: path} }

// HEAD matches HEAD requests on a path glob.
func HEAD(path string) Matcher { return Matcher{method: http.MethodHead, path: path} }

// Host narrows the match to a host.
func (m Matcher) Host(h string) Matcher { m.host = h; return m }

// Status narrows the match to a response status.
func (m Matcher) Status(s int) Matcher { m.status = s; return m }

// Cache narrows the match to a cache status (HIT, MISS, LIVE, STALE).
func (m Matcher) Cache(c string) Matcher { m.cache = c; return m }

// CacheHit narrows the match to cache HITs.
func (m Matcher) CacheHit() Matcher { return m.Cache("HIT") }

// CacheMiss narrows the match to cache MISSes.
func (m Matcher) CacheMiss() Matcher { return m.Cache("MISS") }

// Matches reports whether e satisfies m.
func (m Matcher) Matches(e Event) bool {
	if m.method != "" && !strings.EqualFold(m.method, e.Method) {
		return false
	}
	if m.host != "" && m.host != e.Host {
		return false
	}
	if m.status != 0 && m.status != e.Status {
		return false
	}
	if m.cache != "" && !strings.EqualFold(m.cache, e.Cache) {
		return false
	}
	if m.path != "" && !globRegexp(m.path).MatchString(e.Path) {
		return false
	}
	return true
}

// String renders the matcher the way a failure message shows it.
func (m Matcher) String() string {
	method := m.method
	if method == "" {
		method = "*"
	}
	s := method + " " + m.host + m.path
	if m.status != 0 {
		s += fmt.Sprintf(" -> %d", m.status)
	}
	if m.cache != "" {
		s += " cache=" + m.cache
	}
	return s
}

// Find returns the events matching m, in order.
func Find(events []Event, m Matcher) []Event {
	var out []Event
	for _, e := range events {
		if m.Matches(e) {
			out = append(out, e)
		}
	}
	return out
}

// InOrder reports whether events contains a match for each matcher in the
// given relative order (other events may interleave). On failure it returns
// the index of the first matcher with no match after its predecessor.
func InOrder(events []Event, ms ...Matcher) (int, bool) {
	pos := 0
	for i, m := range ms {
		found := false
		for ; pos < len(events); pos++ {
			if m.Matches(events[pos]) {
				found = true
				pos++
				break
			}
		}
		if !found {
			return i, false
		}
	}
	return 0, true
}

// Format renders events one per line for diagnostics.
func Format(events []Event) string {
	if len(events) == 0 {
		return "  (none)"
	}
	var b strings.Builder
	for i, e := range events {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("  " + e.String())
	}
	return b.String()
}

func globRegexp(glob string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case c == '*' && i+1 < len(glob) && glob[i+1] == '*':
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}
