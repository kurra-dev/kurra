// Package homebrewpackage maps homebrew/core formulae to the ghcr.io
// repositories that hold their bottles, and reads a formula's identity and
// bottle digests from a bottle index.
package homebrewpackage

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/kurra-dev/kurra/internal/homebrewversion"
)

const (
	// GHCRHost is where Homebrew publishes its bottles, and the only upstream
	// a homebrew registry reads.
	GHCRHost = "ghcr.io"
	// CorePrefix is the repository prefix of homebrew/core's bottles.
	CorePrefix = "homebrew/core/"
	// PortableRuby is the formula brew installs its own Ruby from.
	PortableRuby = "portable-ruby"
	// LegacyPortableRubyRepository holds the portable Ruby of brew before 5.1,
	// which names it by this full tap name. Newer brew reads
	// homebrew/core/portable-ruby.
	LegacyPortableRubyRepository = "homebrew/portable-ruby/portable-ruby"

	maxFormulaLen = 100
	// maxCandidateX caps the x's an unknown repository may have: each may
	// have been a +, so the readings double with every one. homebrew/core's
	// names have at most two.
	maxCandidateX = 3
)

var (
	formulaRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*(@[a-z0-9+._-]+)?$`)
	bottleTagRe = regexp.MustCompile(`^[a-z0-9_]+$`)
	sha256Hex   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	imageName   = strings.NewReplacer("@", "/", "+", "x")
)

// ValidFormula reports whether name has the shape of a homebrew/core formula
// name: lowercase letters, digits and + . _ -, and at most one @ suffix.
func ValidFormula(name string) bool {
	return len(name) <= maxFormulaLen && formulaRe.MatchString(name)
}

// Repository is the ghcr.io repository of formula's bottles, as brew names it:
// @ becomes / and + becomes x.
func Repository(formula string) string {
	return CorePrefix + imageName.Replace(formula)
}

// Candidates are the formulae whose bottles repository may hold, for a
// repository the formula list does not name. x maps back to x or +, so an
// unknown repository has one reading per combination; one with more than
// three x's has none. A repository outside homebrew/core has none either,
// except the legacy portable Ruby one.
func Candidates(repository string) []string {
	if repository == LegacyPortableRubyRepository {
		return []string{PortableRuby}
	}
	rest, ok := strings.CutPrefix(repository, CorePrefix)
	if !ok || rest == "" || strings.Count(rest, "/") > 1 || strings.Count(rest, "x") > maxCandidateX {
		return nil
	}
	out := []string{strings.Replace(rest, "/", "@", 1)}
	for i := range len(out[0]) {
		if out[0][i] != 'x' {
			continue
		}
		for _, c := range out[:len(out):len(out)] {
			out = append(out, c[:i]+"+"+c[i+1:])
		}
	}
	valid := out[:0]
	for _, c := range out {
		if ValidFormula(c) && Repository(c) == repository {
			valid = append(valid, c)
		}
	}
	return valid
}

// ErrInvalidIndex wraps every reason ParseIndex refuses an index.
var ErrInvalidIndex = errors.New("invalid homebrew bottle index")

// Bottle is one platform's bottle in an index.
type Bottle struct {
	// Digest is the bottle blob's digest, sha256:<hex>.
	Digest string
	// Tag is brew's bottle tag: arm64_sonoma, x86_64_linux, all.
	Tag string
}

// Index is what a bottle index says about the formula version it lists.
type Index struct {
	Formula string
	// Version is the formula's <version>[_<revision>].
	Version string
	// Rebuild counts rebuilds of the same version and revision.
	Rebuild int
	// License is the SPDX expression the index names, "" if none: indexes
	// pushed before brew recorded one have none.
	License string
	Bottles []Bottle
}

const (
	annTitle    = "org.opencontainers.image.title"
	annVersion  = "org.opencontainers.image.version"
	annRefName  = "org.opencontainers.image.ref.name"
	annLicenses = "org.opencontainers.image.licenses"
	annDigest   = "sh.brew.bottle.digest"
	annLicense  = "sh.brew.license"
)

type wireIndex struct {
	Annotations map[string]string `json:"annotations"`
	Manifests   []struct {
		Annotations map[string]string `json:"annotations"`
	} `json:"manifests"`
}

// ParseIndex reads the index at repository's tag. It refuses an index that
// names another formula than repository holds, or any bottle whose digest or
// tag it cannot read: a partly read index could map a digest to the wrong
// formula.
func ParseIndex(repository string, body []byte) (Index, error) {
	var w wireIndex
	if err := json.Unmarshal(body, &w); err != nil {
		return Index{}, fmt.Errorf("%w: %v", ErrInvalidIndex, err)
	}
	formula, err := formulaOf(repository, w.Annotations[annTitle])
	if err != nil {
		return Index{}, err
	}
	ix := Index{Formula: formula, Version: w.Annotations[annVersion], License: w.Annotations[annLicenses]}
	if !homebrewversion.Valid(ix.Version) {
		return Index{}, fmt.Errorf("%w: version %q", ErrInvalidIndex, ix.Version)
	}
	if ix.Rebuild, err = rebuildOf(ix.Version, w.Annotations[annRefName]); err != nil {
		return Index{}, err
	}
	if len(w.Manifests) == 0 {
		return Index{}, fmt.Errorf("%w: no bottles", ErrInvalidIndex)
	}
	prefix, suffix := ix.Version+".", ""
	if ix.Rebuild > 0 {
		suffix = "." + strconv.Itoa(ix.Rebuild)
	}
	seen := map[string]bool{}
	licenses := map[string]bool{}
	for _, m := range w.Manifests {
		hex, name := m.Annotations[annDigest], m.Annotations[annRefName]
		tag, ok := strings.CutPrefix(name, prefix)
		if ok {
			tag, ok = strings.CutSuffix(tag, suffix)
		}
		switch {
		case !sha256Hex.MatchString(hex):
			return Index{}, fmt.Errorf("%w: bottle %q has digest %q", ErrInvalidIndex, name, hex)
		case !ok || !bottleTagRe.MatchString(tag):
			return Index{}, fmt.Errorf("%w: bottle name %q does not match version %q", ErrInvalidIndex, name, ix.Version)
		case seen[tag]:
			return Index{}, fmt.Errorf("%w: bottle tag %q listed twice", ErrInvalidIndex, tag)
		}
		seen[tag] = true
		licenses[m.Annotations[annLicense]] = true
		ix.Bottles = append(ix.Bottles, Bottle{Digest: "sha256:" + hex, Tag: tag})
	}
	// An index without its own licence takes the bottles' when they agree.
	if ix.License == "" && len(licenses) == 1 {
		for l := range licenses {
			ix.License = l
		}
	}
	return ix, nil
}

func formulaOf(repository, title string) (string, error) {
	if repository == LegacyPortableRubyRepository {
		if title != LegacyPortableRubyRepository {
			return "", fmt.Errorf("%w: %s lists %q", ErrInvalidIndex, repository, title)
		}
		return PortableRuby, nil
	}
	if !ValidFormula(title) || Repository(title) != repository {
		return "", fmt.Errorf("%w: %s lists %q", ErrInvalidIndex, repository, title)
	}
	return title, nil
}

// rebuildOf reads the rebuild from the index's own name, <version> or
// <version>-<rebuild>.
func rebuildOf(version, refName string) (int, error) {
	if refName == version {
		return 0, nil
	}
	rest, ok := strings.CutPrefix(refName, version+"-")
	if n, err := strconv.Atoi(rest); ok && err == nil && n > 0 && strconv.Itoa(n) == rest {
		return n, nil
	}
	return 0, fmt.Errorf("%w: index name %q does not match version %q", ErrInvalidIndex, refName, version)
}
