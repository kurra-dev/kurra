package osv

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// gemComparator orders RubyGems versions as Gem::Version does: a version
// splits into numeric and alphabetic segments, a letter-bearing segment marks
// a prerelease that sorts before the release, and trailing zeros do not count.
type gemComparator struct{}

var (
	gemVersionPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9a-zA-Z]+)*(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	gemSegmentPattern = regexp.MustCompile(`[0-9]+|[a-zA-Z]+`)
)

// gemSegment is a numeric segment, or a string one when text is set.
type gemSegment struct {
	num  int
	text string
}

func (s gemSegment) isText() bool { return s.text != "" }

func parseGemVersion(v string) ([]gemSegment, error) {
	v = strings.TrimSpace(v)
	if !gemVersionPattern.MatchString(v) {
		return nil, fmt.Errorf("osv: malformed gem version %q", v)
	}
	// A hyphen introduces a prerelease: "1.0-rc1" is "1.0.pre.rc1".
	v = strings.ReplaceAll(v, "-", ".pre.")
	var segs []gemSegment
	for _, m := range gemSegmentPattern.FindAllString(v, -1) {
		if n, err := strconv.Atoi(m); err == nil {
			segs = append(segs, gemSegment{num: n})
			continue
		} else if m[0] >= '0' && m[0] <= '9' {
			return nil, fmt.Errorf("osv: gem version segment %q out of range: %w", m, err)
		}
		segs = append(segs, gemSegment{text: m})
	}
	return canonicalGemSegments(segs), nil
}

// canonicalGemSegments drops the trailing zeros of the numeric run and of
// whatever follows the first text segment, as Gem::Version#canonical_segments.
func canonicalGemSegments(segs []gemSegment) []gemSegment {
	split := len(segs)
	for i, s := range segs {
		if s.isText() {
			split = i
			break
		}
	}
	trim := func(in []gemSegment) []gemSegment {
		for len(in) > 0 && !in[len(in)-1].isText() && in[len(in)-1].num == 0 {
			in = in[:len(in)-1]
		}
		return in
	}
	out := trim(append([]gemSegment(nil), segs[:split]...))
	return append(out, trim(append([]gemSegment(nil), segs[split:]...))...)
}

func (gemComparator) Compare(a, b string) (int, error) {
	sa, err := parseGemVersion(a)
	if err != nil {
		return 0, err
	}
	sb, err := parseGemVersion(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < max(len(sa), len(sb)); i++ {
		var x, y gemSegment
		if i < len(sa) {
			x = sa[i]
		}
		if i < len(sb) {
			y = sb[i]
		}
		switch {
		case x == y:
			continue
		case x.isText() && !y.isText():
			return -1, nil
		case !x.isText() && y.isText():
			return 1, nil
		case x.isText():
			return strings.Compare(x.text, y.text), nil
		case x.num < y.num:
			return -1, nil
		default:
			return 1, nil
		}
	}
	return 0, nil
}
