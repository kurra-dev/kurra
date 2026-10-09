package osv

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// composerComparator orders Composer versions as its version parser does: up
// to four numeric parts, then a stability suffix (dev < alpha < beta < RC <
// stable < patch) with its own number. A leading "v" and build metadata
// after "+" are ignored.
type composerComparator struct{}

var composerVersionPattern = regexp.MustCompile(`(?i)^v?([0-9]+(?:\.[0-9]+){0,3})(?:[._-]?(dev|alpha|a|beta|b|rc|patch|pl|p)[._-]?([0-9]+)?)?(?:[._-]?([0-9]+))?$`)

// composerStability orders the suffixes; a plain release is 4.
var composerStability = map[string]int{
	"dev": 0, "alpha": 1, "a": 1, "beta": 2, "b": 2, "rc": 3, "patch": 5, "pl": 5, "p": 5,
}

type composerVersion struct {
	parts     [4]int
	stability int
	number    int
}

func parseComposerVersion(v string) (composerVersion, error) {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	m := composerVersionPattern.FindStringSubmatch(v)
	if m == nil {
		return composerVersion{}, fmt.Errorf("osv: malformed composer version %q", v)
	}
	out := composerVersion{stability: 4}
	for i, p := range strings.Split(m[1], ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return composerVersion{}, fmt.Errorf("osv: composer version part %q out of range: %w", p, err)
		}
		out.parts[i] = n
	}
	if m[2] != "" {
		out.stability = composerStability[strings.ToLower(m[2])]
		out.number, _ = strconv.Atoi(m[3])
	} else if m[3] != "" {
		out.number, _ = strconv.Atoi(m[3])
	}
	return out, nil
}

func (composerComparator) Compare(a, b string) (int, error) {
	va, err := parseComposerVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := parseComposerVersion(b)
	if err != nil {
		return 0, err
	}
	for i := range va.parts {
		if va.parts[i] != vb.parts[i] {
			return cmpInt(va.parts[i], vb.parts[i]), nil
		}
	}
	if va.stability != vb.stability {
		return cmpInt(va.stability, vb.stability), nil
	}
	return cmpInt(va.number, vb.number), nil
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
