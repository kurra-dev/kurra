package osv

import (
	"fmt"
	"strconv"
	"strings"
)

// rpmComparator orders RPM versions written as [epoch:]version[-release], as
// rpm does: epoch numerically, then version and release each by rpmvercmp.
type rpmComparator struct{}

func (rpmComparator) Compare(a, b string) (int, error) {
	ea, va, ra, err := splitEVR(a)
	if err != nil {
		return 0, err
	}
	eb, vb, rb, err := splitEVR(b)
	if err != nil {
		return 0, err
	}
	switch {
	case ea < eb:
		return -1, nil
	case ea > eb:
		return 1, nil
	}
	if c := rpmVerCmp(va, vb); c != 0 {
		return c, nil
	}
	// A side without a release matches any release, as rpm treats it.
	if ra == "" || rb == "" {
		return 0, nil
	}
	return rpmVerCmp(ra, rb), nil
}

// splitEVR splits an epoch:version-release string. The release is what
// follows the last hyphen, so a version cannot hold one.
func splitEVR(s string) (epoch int, version, release string, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, "", "", fmt.Errorf("osv: empty rpm version")
	}
	if e, rest, ok := strings.Cut(s, ":"); ok {
		epoch, err = strconv.Atoi(e)
		if err != nil || epoch < 0 {
			return 0, "", "", fmt.Errorf("osv: malformed rpm epoch in %q", s)
		}
		s = rest
	}
	if i := strings.LastIndexByte(s, '-'); i >= 0 {
		version, release = s[:i], s[i+1:]
	} else {
		version = s
	}
	if version == "" {
		return 0, "", "", fmt.Errorf("osv: malformed rpm version %q", s)
	}
	return epoch, version, release, nil
}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// rpmVerCmp is rpm's rpmvercmp: alternating runs of digits and letters
// compared pairwise, digits newer than letters, "~" before everything and "^"
// after the end of the string but before anything else.
func rpmVerCmp(a, b string) int {
	if a == b {
		return 0
	}
	i, j := 0, 0
	skip := func(s string, k int) int {
		for k < len(s) && !isDigit(s[k]) && !isAlpha(s[k]) && s[k] != '~' && s[k] != '^' {
			k++
		}
		return k
	}
	at := func(s string, k int) byte {
		if k < len(s) {
			return s[k]
		}
		return 0
	}
	for i < len(a) || j < len(b) {
		i, j = skip(a, i), skip(b, j)
		ca, cb := at(a, i), at(b, j)
		if ca == '~' || cb == '~' {
			if ca != '~' {
				return 1
			}
			if cb != '~' {
				return -1
			}
			i++
			j++
			continue
		}
		if ca == '^' || cb == '^' {
			switch {
			case ca == 0:
				return -1
			case cb == 0:
				return 1
			case ca != '^':
				return 1
			case cb != '^':
				return -1
			}
			i++
			j++
			continue
		}
		if ca == 0 || cb == 0 {
			break
		}
		si, sj := i, j
		numeric := isDigit(ca)
		for si < len(a) && ((numeric && isDigit(a[si])) || (!numeric && isAlpha(a[si]))) {
			si++
		}
		for sj < len(b) && ((numeric && isDigit(b[sj])) || (!numeric && isAlpha(b[sj]))) {
			sj++
		}
		if sj == j {
			// The other side has a segment of the other kind: numeric is newer.
			if numeric {
				return 1
			}
			return -1
		}
		x, y := a[i:si], b[j:sj]
		if numeric {
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if len(x) != len(y) {
				if len(x) > len(y) {
					return 1
				}
				return -1
			}
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
		i, j = si, sj
	}
	switch {
	case i >= len(a) && j >= len(b):
		return 0
	case i < len(a):
		return 1
	default:
		return -1
	}
}
