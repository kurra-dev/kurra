// Package reservations holds a hosted registry's reserved names: which
// package names a reservation covers, when two reservations overlap, and the
// stores and decisions built on that (strict mode, the ever-hosted record
// and the mirror deny decision).
//
// Every reservation pattern, in every ecosystem, is turned into a small set
// of globs where "*" matches any run of characters (including none). A
// namespace-style pattern such as the npm scope "@acme" becomes
// ["@acme", "@acme/*"]. Covering is then "some glob matches the name" and
// overlapping is "some glob of one intersects some glob of the other", so one
// well-tested engine serves all ecosystems.
package reservations

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpath"
)

// ErrInvalidPattern is returned for a pattern the ecosystem cannot reserve.
var ErrInvalidPattern = errors.New("reservations: invalid pattern")

// MaxPatternLen bounds a pattern's length in bytes.
const MaxPatternLen = 255

// rule is one ecosystem's matching behaviour.
type rule struct {
	// norm folds a name or pattern into the ecosystem's canonical form.
	norm func(string) string
	// globs validates a normalised pattern and expands it to its glob set.
	globs func(p string) ([]string, error)
	// key picks the part of a normalised name a pattern is matched
	// against (the vendor of a Composer name, the groupId of a Maven key).
	key func(string) string
	// unit is set when a pattern names a leading unit of a name (a vendor, a
	// namespace) rather than a whole package, so even a pattern without a
	// wildcard is a namespace and never one exact package.
	unit bool
}

func identity(s string) string { return s }

func lower(s string) string { return strings.ToLower(s) }

// beforeSep returns the part of s before the first sep, or all of s.
func beforeSep(sep string) func(string) string {
	return func(s string) string {
		before, _, _ := strings.Cut(s, sep)
		return before
	}
}

var (
	pypiSeparators = regexp.MustCompile(`[-_.]+`)

	// Charsets are checked on normalised patterns, so they are lowercase
	// where the ecosystem folds case.
	reGlobPyPI     = regexp.MustCompile(`^[a-z0-9*-]+$`)
	reGlobCargo    = regexp.MustCompile(`^[a-z0-9*-]+$`)
	reGlobRubyGems = regexp.MustCompile(`^[a-z0-9*._-]+$`)
	reGlobApt      = regexp.MustCompile(`^[a-z0-9*+.-]+$`)
	reGlobApk      = regexp.MustCompile(`^[a-z0-9*._+-]+$`)
	reGlobHomebrew = regexp.MustCompile(`^[a-z0-9*._+@-]+$`)
	reGlobRPM      = regexp.MustCompile(`^[A-Za-z0-9*._+-]+$`)
	reGlobNPM      = regexp.MustCompile(`^[a-z0-9*._~-]+$`)
	reNPMScope     = regexp.MustCompile(`^@[a-z0-9][a-z0-9._~-]*$`)
	reNPMName      = regexp.MustCompile(`^[a-z0-9][a-z0-9._~-]*$`)
	reMavenSeg     = regexp.MustCompile(`^[a-z0-9_-]+$`)
	reNuGetSeg     = regexp.MustCompile(`^[a-z0-9_-]+$`)
	reGoSeg        = regexp.MustCompile(`^[a-z0-9._~-]+$`)
	// Distribution spec path component: lowercase alphanumerics joined
	// by ".", "_", "__" or runs of "-".
	// https://github.com/opencontainers/distribution-spec/blob/main/spec.md
	reOCISeg = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	// Composer vendor names (https://getcomposer.org/doc/04-schema.md#name).
	reComposerVendor = regexp.MustCompile(`^[a-z0-9](?:[_.-]?[a-z0-9]+)*$`)
	reTerraformNS    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]*[a-z0-9])?$`)
	reHelmPrefix     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

// globPattern accepts an exact name or a glob. A pattern may not start with
// "*": a leading wildcard would claim names across the whole registry.
func globPattern(charset *regexp.Regexp) func(string) ([]string, error) {
	return func(p string) ([]string, error) {
		switch {
		case !charset.MatchString(p):
			return nil, fmt.Errorf("%w: contains characters this ecosystem's names cannot have", ErrInvalidPattern)
		case strings.HasPrefix(p, "*"):
			return nil, fmt.Errorf("%w: must not start with *", ErrInvalidPattern)
		case strings.Contains(p, "**"):
			return nil, fmt.Errorf("%w: ** is not allowed", ErrInvalidPattern)
		}
		return []string{p}, nil
	}
}

// segmentPrefix accepts a name prefix made of whole sep-separated segments:
// it covers the prefix itself and everything below it. check validates one
// segment; extra, if set, validates the whole prefix.
func segmentPrefix(sep string, check func(string) bool, extra func(string) error) func(string) ([]string, error) {
	return func(p string) ([]string, error) {
		for _, seg := range strings.Split(p, sep) {
			if seg == "" {
				return nil, fmt.Errorf("%w: empty segment", ErrInvalidPattern)
			}
			if !check(seg) {
				return nil, fmt.Errorf("%w: segment %q has characters this ecosystem's names cannot have", ErrInvalidPattern, seg)
			}
		}
		if extra != nil {
			if err := extra(p); err != nil {
				return nil, err
			}
		}
		return []string{p, p + sep + "*"}, nil
	}
}

func matches(re *regexp.Regexp) func(string) bool { return re.MatchString }

// exactUnit accepts one name (a vendor, a namespace) that is matched against
// the name's leading unit.
func exactUnit(re *regexp.Regexp) func(string) ([]string, error) {
	return func(p string) ([]string, error) {
		if !re.MatchString(p) {
			return nil, fmt.Errorf("%w: not a valid name for this ecosystem", ErrInvalidPattern)
		}
		return []string{p}, nil
	}
}

var rules = map[ecosystem.Ecosystem]rule{
	// npm: "@acme" reserves a scope (every @acme/x); "@acme/x" and "x"
	// reserve one name; an unscoped name may be a glob.
	ecosystem.NPM: {norm: lower, key: identity, globs: func(p string) ([]string, error) {
		if !strings.HasPrefix(p, "@") {
			return globPattern(reGlobNPM)(p)
		}
		scope, name, hasName := strings.Cut(p, "/")
		switch {
		case !reNPMScope.MatchString(scope):
			return nil, fmt.Errorf("%w: not a valid npm scope", ErrInvalidPattern)
		case !hasName:
			return []string{scope, scope + "/*"}, nil
		case !reNPMName.MatchString(name):
			return nil, fmt.Errorf("%w: not a valid npm package name", ErrInvalidPattern)
		}
		return []string{p}, nil
	}},

	// PEP 503 normalisation: runs of "-", "_" and "." are one "-", and case
	// is folded. https://peps.python.org/pep-0503/#normalized-names
	ecosystem.PyPI: {norm: func(s string) string {
		return pypiSeparators.ReplaceAllString(strings.ToLower(s), "-")
	}, key: identity, globs: globPattern(reGlobPyPI)},

	// crates.io treats "-" and "_" as the same character and folds case when
	// checking that a name is unique.
	// https://doc.rust-lang.org/cargo/reference/registry-index.html#index-files
	ecosystem.Cargo: {norm: func(s string) string {
		return strings.ReplaceAll(strings.ToLower(s), "_", "-")
	}, key: identity, globs: globPattern(reGlobCargo)},

	// rubygems.org refuses a gem whose name differs from an existing one
	// only by case, so names are compared folded.
	ecosystem.RubyGems: {norm: lower, key: identity, globs: globPattern(reGlobRubyGems)},

	// Maven groupIds are case-sensitive on the wire; folding here only
	// widens what a reservation covers, which is the safe direction. A
	// name is "groupId:artifactId" or a bare groupId, matched on groupId.
	ecosystem.Maven: {norm: lower, key: beforeSep(":"),
		globs: segmentPrefix(".", matches(reMavenSeg), nil)},

	// NuGet ids are case-insensitive. A prefix is whole dot-separated
	// segments; a trailing ".*" (the notation nuget.org uses) is accepted.
	// https://learn.microsoft.com/nuget/nuget-org/id-prefix-reservation
	ecosystem.NuGet: {norm: func(s string) string {
		return strings.TrimSuffix(strings.ToLower(s), ".*")
	}, key: identity, globs: segmentPrefix(".", matches(reNuGetSeg), nil)},

	// A Composer vendor is everything before the "/" in vendor/package.
	ecosystem.Composer: {norm: lower, key: beforeSep("/"), globs: exactUnit(reComposerVendor), unit: true},

	// Terraform namespaces are flat; a name is namespace/name/system.
	ecosystem.Terraform: {norm: lower, key: beforeSep("/"), globs: exactUnit(reTerraformNS), unit: true},

	// Go module paths: whole "/"-separated elements, and the first element
	// must be a domain-like name. Paths are case-sensitive, but a
	// case-insensitive file system cannot hold two that differ by case,
	// so they are folded. A GOPROXY-escaped name ("!azure") is unescaped
	// first, so both spellings of a module are the same name.
	ecosystem.Go: {norm: func(s string) string { return strings.ToLower(gomodpath.Canonical(s)) }, key: identity,
		globs: segmentPrefix("/", matches(reGoSeg), func(p string) error {
			first, _, _ := strings.Cut(p, "/")
			if !strings.Contains(first, ".") {
				return fmt.Errorf("%w: the first path element must contain a dot", ErrInvalidPattern)
			}
			if p == "golang.org/toolchain" || strings.HasPrefix(p, "golang.org/toolchain/") {
				return fmt.Errorf("%w: golang.org/toolchain cannot be reserved", ErrInvalidPattern)
			}
			return nil
		})},

	// OCI repository names: whole "/"-separated path components.
	ecosystem.Docker: {norm: lower, key: identity,
		globs: segmentPrefix("/", matches(reOCISeg), nil)},

	// A Helm pattern is a literal prefix of the chart name with no
	// boundary, so "acme" covers "acme" and "acme-web". A trailing "*" is
	// accepted and means the same.
	ecosystem.Helm: {norm: func(s string) string {
		return strings.TrimSuffix(strings.ToLower(s), "*")
	}, key: identity, globs: func(p string) ([]string, error) {
		if !reHelmPrefix.MatchString(p) {
			return nil, fmt.Errorf("%w: not a valid chart name prefix", ErrInvalidPattern)
		}
		return []string{p + "*"}, nil
	}},

	// Debian package names are lowercase; rpm names are case-sensitive.
	ecosystem.Apt: {norm: lower, key: identity, globs: globPattern(reGlobApt)},
	ecosystem.RPM: {norm: identity, key: identity, globs: globPattern(reGlobRPM)},
	ecosystem.Apk: {norm: lower, key: identity, globs: globPattern(reGlobApk)},
	// Homebrew formula names, such as openssl@3 or gtk+3.
	ecosystem.Homebrew: {norm: lower, key: identity, globs: globPattern(reGlobHomebrew)},
}

// ValidPatternEcosystem reports whether reservations exist for ecosystem.
func ValidPatternEcosystem(eco ecosystem.Ecosystem) bool {
	_, ok := rules[eco]
	return ok
}

// compile normalises and validates a pattern and expands it to its globs.
func compile(eco ecosystem.Ecosystem, pattern string) (normalized string, globs []string, err error) {
	r, ok := rules[eco]
	if !ok {
		return "", nil, fmt.Errorf("%w: unknown ecosystem %q", ErrInvalidPattern, eco)
	}
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || len(pattern) > MaxPatternLen {
		return "", nil, fmt.Errorf("%w: must be 1 to %d characters", ErrInvalidPattern, MaxPatternLen)
	}
	normalized = r.norm(pattern)
	if normalized == "" {
		return "", nil, fmt.Errorf("%w: empty after normalisation", ErrInvalidPattern)
	}
	if globs, err = r.globs(normalized); err != nil {
		return "", nil, err
	}
	return normalized, globs, nil
}

// ValidatePattern reports whether pattern is a valid reservation for the
// ecosystem. The error wraps ErrInvalidPattern.
func ValidatePattern(ecosystem ecosystem.Ecosystem, pattern string) error {
	_, _, err := compile(ecosystem, pattern)
	return err
}

// NormalizePattern validates pattern and returns its canonical form, the
// string that is stored and compared.
func NormalizePattern(ecosystem ecosystem.Ecosystem, pattern string) (string, error) {
	n, _, err := compile(ecosystem, pattern)
	return n, err
}

// Globs expands a reservation pattern to the globs it covers names with
// ("*" matches any run of characters), for callers that search stored names.
// Match keys are not names for ecosystems that match a leading unit of the
// name (Maven, Composer), so use it where a pattern is matched against the
// whole name, as npm does.
func Globs(ecosystem ecosystem.Ecosystem, pattern string) ([]string, error) {
	_, globs, err := compile(ecosystem, pattern)
	return globs, err
}

// IsExactName reports whether the pattern names exactly one package rather
// than a namespace or a glob: a single glob without a wildcard. It is the
// kind of reservation whose name a mirror upstream can be asked about; an npm
// scope expands to two globs and is not exact, and a Composer vendor or a
// Terraform namespace is a namespace even though it has no wildcard.
func IsExactName(eco ecosystem.Ecosystem, pattern string) bool {
	_, globs, err := compile(eco, pattern)
	return err == nil && !rules[eco].unit && len(globs) == 1 && !strings.Contains(globs[0], "*")
}

// NormalizeName returns a package name in the ecosystem's canonical form
// (PyPI's PEP 503 name, a lowercase npm name, ...). An unknown ecosystem
// leaves the name unchanged.
func NormalizeName(eco ecosystem.Ecosystem, name string) string {
	r, ok := rules[eco]
	if !ok {
		return name
	}
	return r.norm(strings.TrimSpace(name))
}

// Covers reports whether a reservation of pattern covers the package name.
// An invalid pattern or unknown ecosystem covers nothing; callers validate
// patterns when they are created.
func Covers(eco ecosystem.Ecosystem, pattern, name string) bool {
	_, globs, err := compile(eco, pattern)
	if err != nil {
		return false
	}
	return coversGlobs(rules[eco], globs, name)
}

func coversGlobs(r rule, globs []string, name string) bool {
	key := r.key(r.norm(strings.TrimSpace(name)))
	for _, g := range globs {
		if globMatch(g, key) {
			return true
		}
	}
	return false
}

// Overlaps reports whether two reservations could cover the same name.
// Invalid patterns overlap nothing.
func Overlaps(ecosystem ecosystem.Ecosystem, a, b string) bool {
	_, ga, err := compile(ecosystem, a)
	if err != nil {
		return false
	}
	_, gb, err := compile(ecosystem, b)
	if err != nil {
		return false
	}
	for _, x := range ga {
		for _, y := range gb {
			if globsIntersect(x, y) {
				return true
			}
		}
	}
	return false
}

// globMatch reports whether name matches glob, where "*" matches any run of
// characters, including none.
func globMatch(glob, name string) bool {
	g, n := 0, 0
	star, mark := -1, 0
	for n < len(name) {
		switch {
		case g < len(glob) && glob[g] == '*':
			star, mark = g, n
			g++
		case g < len(glob) && glob[g] == name[n]:
			g++
			n++
		case star >= 0:
			mark++
			n = mark
			g = star + 1
		default:
			return false
		}
	}
	for g < len(glob) && glob[g] == '*' {
		g++
	}
	return g == len(glob)
}

// globsIntersect reports whether some string matches both globs.
func globsIntersect(a, b string) bool {
	memo := make(map[[2]int]bool)
	seen := make(map[[2]int]bool)
	var inter func(i, j int) bool
	inter = func(i, j int) bool {
		k := [2]int{i, j}
		if seen[k] {
			return memo[k]
		}
		var res bool
		switch {
		case i == len(a):
			res = onlyStars(b[j:])
		case j == len(b):
			res = onlyStars(a[i:])
		case a[i] == '*' && b[j] == '*':
			res = inter(i+1, j) || inter(i, j+1)
		case a[i] == '*':
			// The star either matches nothing or swallows b's next literal.
			res = inter(i+1, j) || inter(i, j+1)
		case b[j] == '*':
			res = inter(i, j+1) || inter(i+1, j)
		default:
			res = a[i] == b[j] && inter(i+1, j+1)
		}
		seen[k], memo[k] = true, res
		return res
	}
	return inter(0, 0)
}

func onlyStars(s string) bool { return strings.Trim(s, "*") == "" }
