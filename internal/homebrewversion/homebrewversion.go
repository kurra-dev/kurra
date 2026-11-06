// Package homebrewversion parses and orders Homebrew versions as brew does: a
// version and an optional revision (<version>[_<revision>], brew's
// PkgVersion), under a formula's version_scheme. The token rules, including
// their quirks, follow brew's Version class.
package homebrewversion

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalid wraps every rejected version.
var ErrInvalid = errors.New("invalid homebrew version")

const maxLen = 256

type kind int

const (
	null kind = iota
	str
	numeric
	alpha
	beta
	pre
	rc
	patch
	post
)

type token struct {
	kind kind
	// s is the token as written; digits is the number a numeric token holds,
	// or a composite token's first run of digits, without leading zeros.
	s, digits string
}

var nullToken = token{kind: null}

// scan finds the tokens in the order brew's SCAN_PATTERN tries them; classify
// then names each, in Token.create's order.
var (
	scan     = regexp.MustCompile(`(?i:alpha[0-9]*|a[0-9]+)|(?i:beta[0-9]*|b[0-9]+)|(?i:pre[0-9]*)|(?i:rc[0-9]*)|(?i:p[0-9]*)|(?i:.post[0-9]+)|[0-9]+|(?i:[a-z]+)`)
	classify = []struct {
		kind kind
		re   *regexp.Regexp
	}{
		{alpha, regexp.MustCompile(`^(?i:alpha[0-9]*|a[0-9]+)$`)},
		{beta, regexp.MustCompile(`^(?i:beta[0-9]*|b[0-9]+)$`)},
		{rc, regexp.MustCompile(`^(?i:rc[0-9]*)$`)},
		{pre, regexp.MustCompile(`^(?i:pre[0-9]*)$`)},
		{patch, regexp.MustCompile(`^(?i:p[0-9]*)$`)},
		{post, regexp.MustCompile(`^(?i:.post[0-9]+)$`)},
		{numeric, regexp.MustCompile(`^[0-9]+$`)},
		{str, regexp.MustCompile(`^(?i:[a-z]+)$`)},
	}
	firstDigits = regexp.MustCompile(`[0-9]+`)
	pkgVersion  = regexp.MustCompile(`^(.+?)(?:_([0-9]+))?$`)
	headVersion = regexp.MustCompile(`^HEAD(?:-.*)?$`)
)

func newToken(s string) token {
	for _, c := range classify {
		if c.re.MatchString(s) {
			t := token{kind: c.kind, s: s}
			switch c.kind {
			case numeric:
				t.digits = trimZeros(s)
			case str:
			default:
				t.digits = trimZeros(firstDigits.FindString(s))
			}
			return t
		}
	}
	// Every scanned token matches one of the patterns above.
	panic("homebrewversion: unclassified token " + s)
}

func trimZeros(s string) string { return strings.TrimLeft(s, "0") }

// compareDigits orders two digit strings without leading zeros by value.
func compareDigits(a, b string) int {
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func (t token) isNumeric() bool { return t.kind == numeric }

func (t token) stringLike() bool { return t.kind != null && t.kind != numeric }

// compare is a <=> b for the token classes of brew's Version.
func (a token) compare(b token) int {
	switch a.kind {
	case null:
		switch b.kind {
		case null:
			return 0
		case numeric:
			if b.digits == "" {
				return 0
			}
			return -1
		case alpha, beta, pre, rc:
			return 1
		default:
			return -1
		}
	case numeric:
		switch b.kind {
		case numeric:
			return compareDigits(a.digits, b.digits)
		case null:
			return -b.compare(a)
		default:
			return 1
		}
	case str:
		return a.compareAsString(b)
	}
	// The composite tokens: one of the same class compares by its number;
	// the others are ranked alpha < beta < pre < rc < patch, post, except that
	// patch and post rank only above alpha to rc, so between them, as against
	// a plain string, they compare as strings.
	if a.kind == b.kind {
		return compareDigits(a.digits, b.digits)
	}
	if rank, ok := prerelease[a.kind]; ok {
		if other, ok := prerelease[b.kind]; ok {
			return cmp.Compare(rank, other)
		}
		if b.kind == patch || b.kind == post {
			return -1
		}
	} else if _, ok := prerelease[b.kind]; ok {
		return 1
	}
	return a.compareAsString(b)
}

var prerelease = map[kind]int{alpha: 0, beta: 1, pre: 2, rc: 3}

// compareAsString is brew's StringToken#<=>.
func (a token) compareAsString(b token) int {
	if b.stringLike() {
		return strings.Compare(a.s, b.s)
	}
	return -b.compare(a)
}

// Version is a parsed version, without its revision.
type Version struct {
	raw    string
	tokens []token
}

func parseVersion(s string) (Version, error) {
	if strings.TrimSpace(s) == "" {
		return Version{}, fmt.Errorf("%w: empty", ErrInvalid)
	}
	found := scan.FindAllString(s, -1)
	if len(found) == 0 {
		return Version{}, fmt.Errorf("%w: %q has no version parts", ErrInvalid, s)
	}
	v := Version{raw: s, tokens: make([]token, len(found))}
	for i, f := range found {
		v.tokens[i] = newToken(f)
	}
	return v, nil
}

func (v Version) head() bool { return headVersion.MatchString(v.raw) }

func (v Version) at(i int) token {
	if i < len(v.tokens) {
		return v.tokens[i]
	}
	return nullToken
}

// Compare orders v and o as brew's Version#<=> does.
func (v Version) Compare(o Version) int {
	if v.raw == o.raw {
		return 0
	}
	switch vh, oh := v.head(), o.head(); {
	case vh && oh:
		return 0
	case vh:
		return 1
	case oh:
		return -1
	}
	// As brew does, a numeric part that is zero against a non-numeric one is
	// skipped, and the walk ends after as many steps on v's side as the
	// longer version has parts.
	for l, r, n := 0, 0, max(len(v.tokens), len(o.tokens)); l < n; {
		a, b := v.at(l), o.at(r)
		c := a.compare(b)
		switch {
		case c == 0:
			l++
			r++
		case a.isNumeric() && !b.isNumeric():
			if a.compare(nullToken) > 0 {
				return 1
			}
			l++
		case !a.isNumeric() && b.isNumeric():
			if b.compare(nullToken) > 0 {
				return -1
			}
			r++
		default:
			return c
		}
	}
	return 0
}

// PkgVersion is a version and its revision.
type PkgVersion struct {
	Version  Version
	revision string
}

// Revision is p's revision, 0 if it has none or it does not fit an int.
func (p PkgVersion) Revision() int {
	n, err := strconv.Atoi(p.revision)
	if err != nil {
		return 0
	}
	return n
}

// Parse parses a <version>[_<revision>] string. It refuses an empty version,
// one with no letters or digits, and anything longer than 256 bytes or
// outside printable ASCII, none of which homebrew/core publishes.
func Parse(s string) (PkgVersion, error) {
	if len(s) > maxLen {
		return PkgVersion{}, fmt.Errorf("%w: longer than %d bytes", ErrInvalid, maxLen)
	}
	for i := range len(s) {
		if s[i] < 0x21 || s[i] > 0x7e {
			return PkgVersion{}, fmt.Errorf("%w: %q is not printable ASCII", ErrInvalid, s)
		}
	}
	m := pkgVersion.FindStringSubmatch(s)
	if m == nil {
		return PkgVersion{}, fmt.Errorf("%w: empty", ErrInvalid)
	}
	v, err := parseVersion(m[1])
	if err != nil {
		return PkgVersion{}, err
	}
	return PkgVersion{Version: v, revision: trimZeros(m[2])}, nil
}

// Valid reports whether s parses.
func Valid(s string) bool {
	_, err := Parse(s)
	return err == nil
}

// Compare orders p and o as brew's PkgVersion#<=> does: by version, then
// revision.
func (p PkgVersion) Compare(o PkgVersion) int {
	if c := p.Version.Compare(o.Version); c != 0 {
		return c
	}
	return compareDigits(p.revision, o.revision)
}

// Compare orders two <version>[_<revision>] strings. err is non-nil when
// either does not parse.
func Compare(a, b string) (int, error) {
	pa, err := Parse(a)
	if err != nil {
		return 0, err
	}
	pb, err := Parse(b)
	if err != nil {
		return 0, err
	}
	return pa.Compare(pb), nil
}

// CompareScheme orders two versions of one formula as brew does when it
// decides what is newer: a higher version_scheme is newer whatever the
// version, and within a scheme Compare decides.
func CompareScheme(aScheme int, a string, bScheme int, b string) (int, error) {
	c, err := Compare(a, b)
	if err != nil {
		return 0, err
	}
	if s := cmp.Compare(aScheme, bScheme); s != 0 {
		return s, nil
	}
	return c, nil
}
