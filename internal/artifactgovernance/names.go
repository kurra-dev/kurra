package artifactgovernance

import (
	"strings"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// CanonicalKey is the spelling an override's name and version are stored and
// matched under. A Go module is named by its module path and version, not by
// the wire encoding of either ("github.com/Azure/x", not
// "github.com/!azure/x"); a Docker Hub official image is named in the library
// namespace ("library/alpine", not "alpine"), as the gate names it; PyPI,
// NuGet, Composer and Terraform names, and NuGet versions, are folded as their
// registries fold them before the gate. Every other ecosystem is named as the
// gate names it. It is the one place an ecosystem whose wire name differs from
// the name an admin types is reconciled.
func CanonicalKey(ecosystem, name, version string) (string, string) {
	ecosystem, _ = catalog.SplitEcosystem(ecosystem)
	switch ecosystem {
	case "go":
		return gomodpath.Canonical(name), gomodpath.Canonical(version)
	case "docker":
		return dockerCanonicalName(name), version
	case "pypi":
		return pypipackage.NormalizeName(name), version
	case "nuget":
		return nugetpackage.IDKey(name), nugetCanonicalVersion(version)
	case "composer", "terraform":
		return strings.ToLower(name), version
	}
	return name, version
}

// nugetCanonicalVersion is version as NuGet puts it in a URL. One that is not
// a NuGet version is only lowercased.
func nugetCanonicalVersion(version string) string {
	if key, err := tombstones.CanonicalVersion(ecosystem.NuGet, version); err == nil {
		return key
	}
	return strings.ToLower(version)
}

// BlockKey folds a canonical name to the key a block is matched under, so that
// a block is not evaded by another spelling the same files are served under:
// any letter case of a Go module path, and any case or separator of a crate
// name. An exception is matched under the canonical name only.
func BlockKey(ecosystem, name string) string {
	ecosystem, _ = catalog.SplitEcosystem(ecosystem)
	switch ecosystem {
	case "go":
		return strings.ToLower(name)
	case "cargo":
		return cargopackage.NameKey(name)
	}
	return name
}

// dockerCanonicalName puts a single-segment repository in the library
// namespace, where Docker Hub stores it.
func dockerCanonicalName(name string) string {
	if name != "" && !strings.Contains(name, "/") {
		return "library/" + name
	}
	return name
}

// Spellings returns every spelling an override of (name, version) may be
// stored under, canonical first: for Go the real one and the escaped one an
// older row or a replica that has not been updated writes; for a Docker Hub
// official image the library name and the short name a row written before
// names were canonical holds. Every other ecosystem has the one; its older rows
// are rewritten at startup (the Postgres store's CanonicalizeOverrides).
func Spellings(ecosystem, name, version string) (names, versions []string) {
	n, v := CanonicalKey(ecosystem, name, version)
	ecosystem, _ = catalog.SplitEcosystem(ecosystem)
	switch ecosystem {
	case "go":
		return spellingPair(n), spellingPair(v)
	case "docker":
		if short, ok := strings.CutPrefix(n, "library/"); ok && short != "" && !strings.Contains(short, "/") {
			return []string{n, short}, []string{v}
		}
	}
	return []string{n}, []string{v}
}

func spellingPair(canonical string) []string {
	if escaped := gomodpath.Escape(canonical); escaped != canonical {
		return []string{canonical, escaped}
	}
	return []string{canonical}
}
