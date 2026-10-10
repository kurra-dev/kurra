package osv

import (
	"fmt"
	"strconv"
	"strings"
)

// dpkgComparator orders Debian package versions as dpkg does
// ([epoch:]upstream[-revision], Debian Policy 5.6.12): epoch numerically,
// then upstream and revision each by alternating runs of non-digits and
// digits, with "~" sorting before everything, even the end of the string.
type dpkgComparator struct{}

func (dpkgComparator) Compare(a, b string) (int, error) {
	ea, ua, ra, err := splitDpkgVersion(a)
	if err != nil {
		return 0, err
	}
	eb, ub, rb, err := splitDpkgVersion(b)
	if err != nil {
		return 0, err
	}
	switch {
	case ea < eb:
		return -1, nil
	case ea > eb:
		return 1, nil
	}
	if c := dpkgVerRevCmp(ua, ub); c != 0 {
		return c, nil
	}
	return dpkgVerRevCmp(ra, rb), nil
}

// splitDpkgVersion splits v into epoch, upstream version and revision. The
// revision is what follows the last hyphen, so the upstream version may hold
// hyphens itself.
func splitDpkgVersion(v string) (epoch int, upstream, revision string, err error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, "", "", fmt.Errorf("osv: empty dpkg version")
	}
	if e, rest, ok := strings.Cut(v, ":"); ok {
		epoch, err = strconv.Atoi(e)
		if err != nil || epoch < 0 {
			return 0, "", "", fmt.Errorf("osv: malformed dpkg epoch in %q", v)
		}
		v = rest
	}
	if i := strings.LastIndexByte(v, '-'); i >= 0 {
		upstream, revision = v[:i], v[i+1:]
	} else {
		upstream = v
	}
	if upstream == "" {
		return 0, "", "", fmt.Errorf("osv: malformed dpkg version %q", v)
	}
	return epoch, upstream, revision, nil
}

// dpkgOrder is a character's weight in the non-digit comparison: "~" before
// the end of the string, the end before letters, letters before the rest.
func dpkgOrder(s string, i int) int {
	if i >= len(s) {
		return 0
	}
	c := s[i]
	switch {
	case c == '~':
		return -1
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return int(c)
	default:
		return int(c) + 256
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func dpkgVerRevCmp(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
			oa, ob := dpkgOrder(a, i), dpkgOrder(b, j)
			if oa != ob {
				if oa < ob {
					return -1
				}
				return 1
			}
			i++
			j++
		}
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}
		diff := 0
		for i < len(a) && isDigit(a[i]) && j < len(b) && isDigit(b[j]) {
			if diff == 0 {
				diff = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if i < len(a) && isDigit(a[i]) {
			return 1
		}
		if j < len(b) && isDigit(b[j]) {
			return -1
		}
		if diff != 0 {
			if diff < 0 {
				return -1
			}
			return 1
		}
	}
	return 0
}
