// Package apkversion parses and compares Alpine package versions. The grammar
// is number(.number)*[letter](_suffix[number])*(~hash)?(-rN)?, ordered as
// apk-tools orders it.
package apkversion

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInvalid wraps every rejected version or file name.
var ErrInvalid = errors.New("invalid apk version")

const maxLen = 256

// suffixRank orders the version suffixes; a missing suffix ranks 0.
var suffixRank = map[string]int{
	"alpha": -4, "beta": -3, "pre": -2, "rc": -1,
	"cvs": 1, "svn": 2, "git": 3, "hg": 4, "p": 5,
}

// Suffix is one _name[number] part. Num is the digits as written, "" if none.
type Suffix struct {
	Name string
	Num  string
}

// Version is a parsed version.
type Version struct {
	// Numbers are the dot-separated digit runs as written.
	Numbers []string
	// Letter is the optional single letter after the numbers, 0 if none.
	Letter   byte
	Suffixes []Suffix
	// Hash is the hex after "~", "" if none. It does not affect ordering.
	Hash string
	// Rev is the digits of "-rN", "" if none.
	Rev string
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isHex(c byte) bool   { return isDigit(c) || (c >= 'a' && c <= 'f') }

// Parse parses s.
func Parse(s string) (Version, error) {
	var v Version
	fail := func(why string) (Version, error) {
		return Version{}, fmt.Errorf("%w: %s in %q", ErrInvalid, why, s)
	}
	if s == "" || len(s) > maxLen {
		return fail("bad length")
	}
	i := 0
	digits := func() string {
		j := i
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		return s[j:i]
	}
	for {
		d := digits()
		if d == "" {
			return fail("expected digits")
		}
		v.Numbers = append(v.Numbers, d)
		if i < len(s) && s[i] == '.' {
			i++
			continue
		}
		break
	}
	if i < len(s) && isLower(s[i]) {
		v.Letter = s[i]
		i++
	}
	for i < len(s) && s[i] == '_' {
		i++
		j := i
		for i < len(s) && isLower(s[i]) {
			i++
		}
		name := s[j:i]
		if _, ok := suffixRank[name]; !ok {
			return fail("unknown suffix")
		}
		v.Suffixes = append(v.Suffixes, Suffix{Name: name, Num: digits()})
	}
	if i < len(s) && s[i] == '~' {
		i++
		j := i
		for i < len(s) && isHex(s[i]) {
			i++
		}
		if i == j {
			return fail("empty hash")
		}
		v.Hash = s[j:i]
	}
	if i < len(s) && s[i] == '-' {
		if i+2 >= len(s) || s[i+1] != 'r' {
			return fail("bad revision")
		}
		i += 2
		v.Rev = digits()
		if v.Rev == "" {
			return fail("bad revision")
		}
	}
	if i != len(s) {
		return fail("trailing characters")
	}
	return v, nil
}

// Valid reports whether s parses.
func Valid(s string) bool {
	_, err := Parse(s)
	return err == nil
}

// String renders v as it was written.
func (v Version) String() string {
	var b strings.Builder
	b.WriteString(strings.Join(v.Numbers, "."))
	if v.Letter != 0 {
		b.WriteByte(v.Letter)
	}
	for _, s := range v.Suffixes {
		b.WriteString("_" + s.Name + s.Num)
	}
	if v.Hash != "" {
		b.WriteString("~" + v.Hash)
	}
	if v.Rev != "" {
		b.WriteString("-r" + v.Rev)
	}
	return b.String()
}

func trimZeros(s string) string {
	s = strings.TrimLeft(s, "0")
	return s
}

// Canonical returns a stable form: versions that compare equal render the same.
// Leading zeros are dropped where they carry no meaning, and a zero suffix
// number or "-r0" is omitted. An unparsable s is returned unchanged.
func Canonical(s string) string {
	v, err := Parse(s)
	if err != nil {
		return s
	}
	for i, n := range v.Numbers {
		if i == 0 {
			if n = trimZeros(n); n == "" {
				n = "0"
			}
			v.Numbers[i] = n
		}
	}
	for i := range v.Suffixes {
		v.Suffixes[i].Num = trimZeros(v.Suffixes[i].Num)
	}
	if v.Rev = trimZeros(v.Rev); v.Rev == "" {
		v.Rev = ""
	}
	return v.String()
}

// compareNum orders two digit runs. After the first component, a run with a
// leading zero is a decimal fraction and orders as text.
func compareNum(a, b string, first bool) int {
	if !first && (a[0] == '0' || b[0] == '0') {
		return strings.Compare(a, b)
	}
	a, b = trimZeros(a), trimZeros(b)
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Compare orders v against o: -1, 0 or 1.
func (v Version) Compare(o Version) int {
	for i := 0; i < len(v.Numbers) || i < len(o.Numbers); i++ {
		switch {
		case i >= len(v.Numbers):
			return -1
		case i >= len(o.Numbers):
			return 1
		}
		if c := compareNum(v.Numbers[i], o.Numbers[i], i == 0); c != 0 {
			return c
		}
	}
	if c := compareInt(int(v.Letter), int(o.Letter)); c != 0 {
		return c
	}
	for i := 0; i < len(v.Suffixes) || i < len(o.Suffixes); i++ {
		var a, b Suffix
		if i < len(v.Suffixes) {
			a = v.Suffixes[i]
		}
		if i < len(o.Suffixes) {
			b = o.Suffixes[i]
		}
		if c := compareInt(suffixRank[a.Name], suffixRank[b.Name]); c != 0 {
			return c
		}
		if a.Num == "" && b.Num == "" {
			continue
		}
		if c := compareNum(orZero(a.Num), orZero(b.Num), true); c != 0 {
			return c
		}
	}
	return compareNum(orZero(v.Rev), orZero(o.Rev), true)
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// Compare orders two version strings. An unparsable version sorts below any
// valid one; two unparsable ones order as text.
func Compare(a, b string) int {
	va, ea := Parse(a)
	vb, eb := Parse(b)
	switch {
	case ea != nil && eb != nil:
		return strings.Compare(a, b)
	case ea != nil:
		return -1
	case eb != nil:
		return 1
	}
	return va.Compare(vb)
}

var (
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]*$`)
	revRe  = regexp.MustCompile(`-r[0-9]+$`)
)

// ValidName reports whether s is an acceptable package name.
func ValidName(s string) bool { return len(s) <= 128 && nameRe.MatchString(s) }

// SplitFilename splits "name-ver-rN.apk" into the name and the version,
// revision included ("ver-rN").
func SplitFilename(file string) (name, version string, err error) {
	base, ok := strings.CutSuffix(file, ".apk")
	if !ok || strings.ContainsAny(base, "/\\") {
		return "", "", fmt.Errorf("%w: bad file name %q", ErrInvalid, file)
	}
	loc := revRe.FindStringIndex(base)
	if loc == nil {
		return "", "", fmt.Errorf("%w: no revision in %q", ErrInvalid, file)
	}
	dash := strings.LastIndexByte(base[:loc[0]], '-')
	if dash <= 0 {
		return "", "", fmt.Errorf("%w: no version in %q", ErrInvalid, file)
	}
	name, version = base[:dash], base[dash+1:]
	if !ValidName(name) || !Valid(version) {
		return "", "", fmt.Errorf("%w: bad name or version in %q", ErrInvalid, file)
	}
	return name, version, nil
}
