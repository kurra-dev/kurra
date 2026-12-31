package minage

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fixLookupTimeout bounds the OSV read: the check only runs for a version the
// age rule would otherwise hide, and a slow read must not hold a request.
const fixLookupTimeout = 3 * time.Second

// OSVFixes is the FixChecker for the security-fix bypass, answered from kurra's
// own OSV.dev copy. It knows Cargo, Go, Maven, NuGet and PyPI: the ecosystems
// OSV records fixed versions for here. For any other ecosystem, or when OSV
// holds nothing for the package, it reports no fix, so the age policy applies.
type OSVFixes struct {
	Store osv.Store
}

var _ FixChecker = (*OSVFixes)(nil)

// FixesAdvisory reports whether art's version is the release some advisory
// names as fixed. Names are matched as the OSV block path matches them.
func (f *OSVFixes) FixesAdvisory(ctx context.Context, art registry.Artifact) (bool, error) {
	if f == nil || f.Store == nil {
		return false, nil
	}
	name, version, ok := fixTarget(art)
	if !ok {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, fixLookupTimeout)
	defer cancel()
	records, err := f.Store.FindAffecting(ctx, art.Ecosystem, name)
	if err != nil {
		return false, err
	}
	for _, r := range records {
		if fixes, determined := osv.FixedAt(art.Ecosystem, version, r.Affected); determined && fixes {
			return true, nil
		}
	}
	return false, nil
}

// fixTarget names the package and version art refers to in OSV's own terms.
// The age gate and the listing filter both end up here, so the version may be
// a plain version, an escaped Go version, or a PyPI file name (the key PyPI
// publish times are stored under).
func fixTarget(art registry.Artifact) (name, version string, ok bool) {
	switch art.Ecosystem {
	case "cargo", "maven", "nuget":
		return art.Name, art.Version, art.Name != "" && art.Version != ""
	case "go":
		// OSV has the real module path and version. The artifact carries them
		// that way; an escaped spelling is accepted too.
		n, v := gomodpath.Canonical(art.Name), gomodpath.Canonical(art.Version)
		return n, v, n != "" && v != ""
	case "pypi":
		// A download has the file in its path; a listing hands the file name
		// over as the version.
		file := art.Path
		if file == "" {
			file = art.Version
		}
		v, found := fileversion.PyPI(art.Name, file)
		return art.Name, v, found
	}
	return "", "", false
}
