package osv

import pep440 "github.com/aquasecurity/go-pep440-version"

// pypiComparator is the pypi PEP 440 comparator, backed by a real,
// correct implementation (the vendored
// github.com/aquasecurity/go-pep440-version) rather than a hand-rolled,
// best-effort tokenizer — unlike comparator_maven.go's mavenComparator,
// which is explicit in its own doc comment about being an approximation
// of Maven's real ordering, not a source of truth. PEP 440 is a fully
// specified total order (epoch, release segment, pre/post/dev release,
// local version segment), so there's nothing bespoke to approximate:
// same posture comparator_cargo.go's semverComparator already takes
// wrapping Masterminds/semver for a fully specified scheme.
//
// OSV.dev's pypi advisory introduced/fixed range boundaries are plain
// PEP 440 version strings — no separate normalization scheme of OSV's
// own — so nothing needs massaging before Parse.
type pypiComparator struct{}

func (pypiComparator) Compare(a, b string) (int, error) {
	va, err := pep440.Parse(a)
	if err != nil {
		return 0, err
	}
	vb, err := pep440.Parse(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}
