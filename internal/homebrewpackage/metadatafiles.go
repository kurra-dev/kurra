package homebrewpackage

import (
	"encoding/json"
	"regexp"
	"time"
)

// The signed metadata files brew reads from HOMEBREW_API_DOMAIN, by brew
// version: 6.0 and later read internal/packages.<bottle tag>.jws.json; 4.6 to
// 5.1 read internal/formula.<tag> and internal/cask.<tag> and the tap
// migrations; 4.4 reads formula.jws.json, cask.jws.json and
// internal/v3/homebrew-core.jws.json. Each is a JWS signed with the key brew
// ships. Unsigned files (internal/executables.txt) are not served.
var (
	metadataFixed = map[string]bool{
		FormulaFile:                       true,
		"cask.jws.json":                   true,
		"formula_tap_migrations.jws.json": true,
		"cask_tap_migrations.jws.json":    true,
		// brew 4.4's; formulae.brew.sh no longer serves it, and its 404 is
		// passed on.
		"internal/v3/homebrew-core.jws.json": true,
	}
	metadataTagged = regexp.MustCompile(`^internal/(packages|formula|cask)\.([a-z0-9_]+)\.jws\.json$`)
)

// AlwaysPrefetched are the metadata files a replica fetches before any client
// asks: the ones of every platform brew 4.6 to 5.1 reads. The tagged files are
// fetched once some client has asked for them (MetadataRequests).
var AlwaysPrefetched = []string{FormulaFile, "cask.jws.json", "formula_tap_migrations.jws.json", "cask_tap_migrations.jws.json"}

// IsTaggedMetadataFile reports whether name is a platform-tagged metadata
// file, whatever its tag.
func IsTaggedMetadataFile(name string) bool { return metadataTagged.MatchString(name) }

// PackagesGeneration is the generation key the seed job publishes the
// packages files' floor under.
const PackagesGeneration = "internal/packages"

// PackagesFloorTag is the platform whose packages file the seed job reads to
// learn the current generation.
const PackagesFloorTag = "x86_64_linux"

// MetadataFile says whether name is a metadata file kurra serves, and the
// bottle tag it is for ("" for a file of every platform). A tagged file is
// served only for a tag knownTag accepts, so a request cannot make kurra ask
// formulae.brew.sh for names it does not publish.
func MetadataFile(name string, knownTag func(string) bool) (tag string, ok bool) {
	if metadataFixed[name] {
		return "", true
	}
	m := metadataTagged.FindStringSubmatch(name)
	if m == nil || !knownTag(m[2]) {
		return "", false
	}
	return m[2], true
}

// IsPackagesFile reports whether name is a packages file, which carries its
// generation time in its signed payload.
func IsPackagesFile(name string) bool {
	m := metadataTagged.FindStringSubmatch(name)
	return m != nil && m[1] == "packages"
}

// GeneratedAt is the generation time a packages file's signed payload
// states (metadata.generated_at). ok is false when it states none.
func GeneratedAt(payload []byte) (time.Time, bool) {
	var p struct {
		Metadata struct {
			GeneratedAt int64 `json:"generated_at"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(payload, &p); err != nil || p.Metadata.GeneratedAt <= 0 {
		return time.Time{}, false
	}
	return time.Unix(p.Metadata.GeneratedAt, 0).UTC(), true
}
