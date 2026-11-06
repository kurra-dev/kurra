// Package tombstones holds the permanent record of removed and purged
// package versions, and the canonical name and version keys it is matched
// on. A tombstone keyed on the spelling a client happened to send could be
// bypassed by sending another spelling of the same version (1.0 for 1.0.0, a
// different case, other separators), so every ecosystem's name and version
// is reduced to one canonical key first.
package tombstones

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
	gosemver "golang.org/x/mod/semver"

	"github.com/kurra-dev/kurra/internal/apkversion"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/reservations"
)

var (
	// ErrInvalidVersion is returned for a version the ecosystem does not
	// allow.
	ErrInvalidVersion = errors.New("tombstones: invalid version")

	// ErrNotTombstonable is returned for a version that is not immutable
	// by convention (a Maven SNAPSHOT, a Composer dev branch): removing it
	// is an ordinary delete and it may be published again.
	ErrNotTombstonable = errors.New("tombstones: version is not tombstonable")
)

// maxVersionLen bounds the version strings that are parsed.
const maxVersionLen = 256

// CanonicalName returns the ecosystem's canonical package name key: the
// name the ever-hosted record uses (PEP 503 for PyPI, folded case where the
// ecosystem is case-insensitive, groupId:artifactId for Maven).
func CanonicalName(eco ecosystem.Ecosystem, name string) (string, error) {
	key, err := reservations.NameKey(eco, name)
	if err != nil {
		return "", err
	}
	if eco == ecosystem.Docker || eco == ecosystem.Helm {
		key = strings.Trim(key, "/")
	}
	return key, nil
}

// CanonicalVersion returns the key a version is tombstoned under. Versions
// of the same release in different spellings give the same key.
//
// Ecosystems whose identity is more than a version string take it in a
// fixed textual form, joined by "/", which no version contains:
//
//	apt       "[epoch:]version[-revision]/architecture"
//	rpm       "[epoch:]version-release/architecture"
//	rubygems  "version" or "version/platform" (platform defaults to ruby)
//	docker    the manifest digest "algorithm:hex"; a tag is rejected
//
// ErrNotTombstonable is returned for Maven SNAPSHOT versions and Composer
// dev versions; ErrInvalidVersion for anything unparsable.
func CanonicalVersion(eco ecosystem.Ecosystem, version string) (string, error) {
	version = strings.TrimSpace(version)
	if version == "" || len(version) > maxVersionLen {
		return "", fmt.Errorf("%w: must be 1 to %d characters", ErrInvalidVersion, maxVersionLen)
	}
	switch eco {
	case ecosystem.PyPI:
		return pypiVersion(version)
	case ecosystem.NPM:
		return semverKey(strings.TrimPrefix(strings.TrimPrefix(version, "="), "v"))
	case ecosystem.Cargo, ecosystem.Terraform, ecosystem.Helm:
		return semverKey(version)
	case ecosystem.Go:
		return goVersion(version)
	case ecosystem.NuGet:
		return nugetVersion(version)
	case ecosystem.RubyGems:
		return rubygemsVersion(version)
	case ecosystem.Composer:
		return composerVersion(version)
	case ecosystem.Maven:
		return mavenVersion(version)
	case ecosystem.Apt:
		return aptVersion(version)
	case ecosystem.RPM:
		return rpmVersion(version)
	case ecosystem.Docker:
		return ociDigest(version)
	case ecosystem.Apk:
		if !apkversion.Valid(version) {
			return "", invalid("not an apk version")
		}
		return apkversion.Canonical(version), nil
	case ecosystem.Homebrew:
		// Mirror only: nothing is published to a homebrew registry, so no
		// version is ever tombstoned there.
		return "", fmt.Errorf("%w: homebrew registries can only be mirrors", ErrNotTombstonable)
	}
	return "", fmt.Errorf("%w: unknown ecosystem %q", ErrInvalidVersion, eco)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidVersion}, args...)...)
}

// stripZeros removes leading zeros from a run of digits, keeping one digit.
func stripZeros(digits string) string {
	if t := strings.TrimLeft(digits, "0"); t != "" {
		return t
	}
	return "0"
}

// semverKey is MAJOR.MINOR.PATCH[-prerelease] with build metadata dropped:
// two versions that differ only in build metadata have the same precedence
// and are the same release. https://semver.org/#spec-item-10
func semverKey(version string) (string, error) {
	v, err := semver.StrictNewVersion(version)
	if err != nil {
		return "", invalid("not a semantic version: %v", err)
	}
	key := fmt.Sprintf("%d.%d.%d", v.Major(), v.Minor(), v.Patch())
	if pre := v.Prerelease(); pre != "" {
		key += "-" + pre
	}
	return key, nil
}

// pypiVersionRE is the PEP 440 version grammar, accepting every spelling
// the specification normalises.
// https://packaging.python.org/en/latest/specifications/version-specifiers/#appendix-parsing-version-strings-with-regular-expressions
var pypiVersionRE = regexp.MustCompile(`(?i)^v?` +
	`(?:(\d+)!)?` + // epoch
	`(\d+(?:\.\d+)*)` + // release
	`(?:[-_.]?(alpha|a|beta|b|preview|pre|c|rc)[-_.]?(\d+)?)?` + // pre-release
	`(?:(?:-(\d+))|(?:[-_.]?(post|rev|r)[-_.]?(\d+)?))?` + // post-release
	`(?:[-_.]?(dev)[-_.]?(\d+)?)?` + // development release
	`(?:\+([a-z0-9]+(?:[-_.][a-z0-9]+)*))?$`) // local version

// pypiVersion returns the PEP 440 canonical form, except that trailing
// zeros of the release segment are dropped (1.0 and 1.0.0 are equal under
// PEP 440 and share a key). The local version is part of the key: 1.0+x and
// 1.0 are different releases.
func pypiVersion(version string) (string, error) {
	m := pypiVersionRE.FindStringSubmatch(version)
	if m == nil {
		return "", invalid("not a PEP 440 version")
	}
	var b strings.Builder
	if e := stripZeros(m[1]); m[1] != "" && e != "0" {
		b.WriteString(e + "!")
	}
	rel := strings.Split(m[2], ".")
	for i := range rel {
		rel[i] = stripZeros(rel[i])
	}
	for len(rel) > 1 && rel[len(rel)-1] == "0" {
		rel = rel[:len(rel)-1]
	}
	b.WriteString(strings.Join(rel, "."))
	if m[3] != "" {
		spelling := map[string]string{
			"alpha": "a", "a": "a", "beta": "b", "b": "b",
			"c": "rc", "rc": "rc", "pre": "rc", "preview": "rc",
		}[strings.ToLower(m[3])]
		b.WriteString(spelling + stripZeros(m[4]))
	}
	switch {
	case m[5] != "":
		b.WriteString(".post" + stripZeros(m[5]))
	case m[6] != "":
		b.WriteString(".post" + stripZeros(m[7]))
	}
	if m[8] != "" {
		b.WriteString(".dev" + stripZeros(m[9]))
	}
	if m[10] != "" {
		parts := pypiLocalSepRE.Split(strings.ToLower(m[10]), -1)
		for i, p := range parts {
			if allDigits(p) {
				parts[i] = stripZeros(p)
			}
		}
		b.WriteString("+" + strings.Join(parts, "."))
	}
	return b.String(), nil
}

func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// goVersion is the canonical semantic version with the v prefix. The
// "+incompatible" suffix is part of the version and kept; other build
// metadata is dropped. A pseudo-version is already canonical and is kept
// exactly: it names one commit.
// https://go.dev/ref/mod#versions
func goVersion(version string) (string, error) {
	if !gosemver.IsValid(version) {
		return "", invalid("not a Go module version")
	}
	canon := gosemver.Canonical(version)
	if gosemver.Build(version) == "+incompatible" {
		canon += "+incompatible"
	}
	return canon, nil
}

// nugetVersionRE: 1 to 4 numeric parts, an optional release label and
// build metadata. https://learn.microsoft.com/nuget/concepts/package-versioning
var nugetVersionRE = regexp.MustCompile(`^(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:\.(\d+))?` +
	`(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z.-]+)?$`)

// nugetVersion normalises as NuGet does: missing parts are zero, the fourth
// part is dropped when it is zero, leading zeros go, release labels are
// case-insensitive and build metadata is ignored.
func nugetVersion(version string) (string, error) {
	m := nugetVersionRE.FindStringSubmatch(version)
	if m == nil {
		return "", invalid("not a NuGet version")
	}
	parts := make([]string, 4)
	for i := range parts {
		parts[i] = "0"
		if m[i+1] != "" {
			parts[i] = stripZeros(m[i+1])
		}
	}
	key := strings.Join(parts[:3], ".")
	if parts[3] != "0" {
		key += "." + parts[3]
	}
	if m[5] != "" {
		ids := strings.Split(strings.ToLower(m[5]), ".")
		for i, id := range ids {
			if allDigits(id) {
				ids[i] = stripZeros(id)
			}
		}
		key += "-" + strings.Join(ids, ".")
	}
	return key, nil
}

var (
	rubygemsSegmentRE  = regexp.MustCompile(`[0-9]+|[a-z]+`)
	rubygemsPlatformRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	rubygemsVersionRE  = regexp.MustCompile(`^[0-9]+(?:\.[0-9A-Za-z]+)*(?:-[0-9A-Za-z.]+)?$`)
	pypiLocalSepRE     = regexp.MustCompile(`[-_.]`)
	debUpstreamRE      = regexp.MustCompile(`^[0-9A-Za-z.+~-]+$`)
	debRevisionRE      = regexp.MustCompile(`^[0-9A-Za-z.+~]+$`)
	rpmArchRE          = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// rubygemsVersion is Gem::Version's canonical segments: trailing zeros of
// the numeric part and of the prerelease part are dropped (1.0 equals
// 1.0.0), and "-" reads as ".pre.". The platform is part of the key
// because name-1.0 and name-1.0-java are separate gems.
func rubygemsVersion(version string) (string, error) {
	ver, platform, hasPlatform := strings.Cut(version, "/")
	if !hasPlatform {
		platform = "ruby"
	}
	if !rubygemsPlatformRE.MatchString(platform) {
		return "", invalid("not a gem platform")
	}
	if !rubygemsVersionRE.MatchString(ver) {
		return "", invalid("not a gem version")
	}
	ver = strings.ReplaceAll(strings.ToLower(ver), "-", ".pre.")
	var nums, rest []string
	inRest := false
	for _, seg := range rubygemsSegmentRE.FindAllString(ver, -1) {
		if !inRest && !allDigits(seg) {
			inRest = true
		}
		if inRest {
			rest = append(rest, seg)
		} else {
			nums = append(nums, stripZeros(seg))
		}
	}
	trim := func(segs []string) []string {
		for len(segs) > 0 && segs[len(segs)-1] == "0" {
			segs = segs[:len(segs)-1]
		}
		return segs
	}
	for i, s := range rest {
		if allDigits(s) {
			rest[i] = stripZeros(s)
		}
	}
	all := append(trim(nums), trim(rest)...)
	return strings.Join(all, ".") + "/" + strings.ToLower(platform), nil
}

var (
	composerClassicRE = regexp.MustCompile(`(?i)^v?(\d{1,5})(\.\d+)?(\.\d+)?(\.\d+)?[._-]?(?:(stable|beta|b|RC|alpha|a|patch|pl|p)((?:[.-]?\d+)*)?)?([.-]?dev)?$`)
	composerDateRE    = regexp.MustCompile(`(?i)^v?(\d{4}(?:[.:-]?\d{2}){1,6}(?:[.:-]?\d{1,3}){0,2})[._-]?(?:(stable|beta|b|RC|alpha|a|patch|pl|p)((?:[.-]?\d+)*)?)?([.-]?dev)?$`)
	composerNonDigit  = regexp.MustCompile(`\D`)
)

// composerVersion is Composer's version_normalized: four numeric parts and
// a normalised stability suffix. Dev versions (branches and -dev
// versions) move when re-published and are not tombstonable.
// https://github.com/composer/semver/blob/main/src/VersionParser.php
func composerVersion(version string) (string, error) {
	lower := strings.ToLower(version)
	if _, _, ok := strings.Cut(lower, "@"); ok {
		lower, _, _ = strings.Cut(lower, "@")
	}
	switch {
	case strings.HasPrefix(lower, "dev-"), lower == "master", lower == "trunk", lower == "default",
		strings.HasSuffix(lower, "-dev"), strings.HasSuffix(lower, ".dev"):
		return "", fmt.Errorf("%w: Composer dev versions are branches", ErrNotTombstonable)
	}
	if i := strings.Index(lower, "+"); i > 0 {
		lower = lower[:i] // build metadata
	}
	var stability, num, dev string
	var base string
	if m := composerClassicRE.FindStringSubmatch(lower); m != nil {
		base = m[1]
		for _, g := range m[2:5] {
			if g == "" {
				g = ".0"
			}
			base += g
		}
		if len(strings.Split(base, ".")) < 4 {
			base += ".0"
		}
		stability, num, dev = m[5], m[6], m[7]
	} else if m := composerDateRE.FindStringSubmatch(lower); m != nil {
		base = composerNonDigit.ReplaceAllString(m[1], ".")
		stability, num, dev = m[2], m[3], m[4]
	} else {
		return "", invalid("not a Composer version")
	}
	if dev != "" {
		return "", fmt.Errorf("%w: Composer dev versions are branches", ErrNotTombstonable)
	}
	switch stability {
	case "", "stable":
		return base, nil
	case "alpha", "a":
		stability = "alpha"
	case "beta", "b":
		stability = "beta"
	case "rc":
		stability = "RC"
	default:
		stability = "patch"
	}
	return base + "-" + stability + strings.TrimLeft(num, ".-"), nil
}

var mavenTimestampSnapshotRE = regexp.MustCompile(`-\d{8}\.\d{6}-\d+$`)

// mavenVersion keeps a release version as written: repository paths are
// literal, so 1.0 and 1.0.0 are different artifacts. SNAPSHOTs, including
// the timestamped instances a repository stores, are mutable by design and
// are not tombstonable.
func mavenVersion(version string) (string, error) {
	if strings.ContainsAny(version, "/\\:*?\"<>| \t\r\n") {
		return "", invalid("not a Maven version")
	}
	if strings.HasSuffix(strings.ToUpper(version), "SNAPSHOT") || mavenTimestampSnapshotRE.MatchString(version) {
		return "", fmt.Errorf("%w: Maven SNAPSHOT versions are mutable", ErrNotTombstonable)
	}
	return version, nil
}

var (
	aptEpochRE = regexp.MustCompile(`^\d+$`)
	aptArchRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	digitRuns  = regexp.MustCompile(`\d+`)
)

// debianNumbers strips leading zeros from every digit run, which the
// Debian comparison treats as equal.
func debianNumbers(s string) string {
	return digitRuns.ReplaceAllStringFunc(s, stripZeros)
}

// aptVersion is epoch:upstream-revision plus architecture. A missing epoch
// is 0 and a missing revision is "0", both of which the Debian ordering
// treats as equal to the written-out form, and digit runs compare as
// numbers so leading zeros do not matter. Upstream letters keep their case.
// https://www.debian.org/doc/debian-policy/ch-controlfields.html#version
func aptVersion(version string) (string, error) {
	ver, arch, ok := strings.Cut(version, "/")
	arch = strings.ToLower(arch)
	if !ok || !aptArchRE.MatchString(arch) {
		return "", invalid("an apt version needs an architecture: version/architecture")
	}
	epoch := "0"
	if e, rest, has := strings.Cut(ver, ":"); has {
		if !aptEpochRE.MatchString(e) {
			return "", invalid("not a Debian epoch")
		}
		epoch, ver = stripZeros(e), rest
	}
	upstream, revision := ver, "0"
	if i := strings.LastIndex(ver, "-"); i >= 0 {
		upstream, revision = ver[:i], ver[i+1:]
	}
	if upstream == "" || upstream[0] < '0' || upstream[0] > '9' ||
		!debUpstreamRE.MatchString(upstream) || !debRevisionRE.MatchString(revision) {
		return "", invalid("not a Debian version")
	}
	return epoch + ":" + debianNumbers(upstream) + "-" + debianNumbers(revision) + "/" + arch, nil
}

var (
	rpmEpochRE = regexp.MustCompile(`^\d+$`)
	rpmTokenRE = regexp.MustCompile(`[0-9]+|[A-Za-z]+|[~^]`)
	rpmAllowed = regexp.MustCompile(`^[0-9A-Za-z._+~^]+$`)
)

// rpmTokens reduces a version or release string to the segments rpmvercmp
// compares: digit runs (leading zeros ignored), letter runs, "~" and "^".
// Every other character only separates segments.
func rpmTokens(s string) string {
	toks := rpmTokenRE.FindAllString(s, -1)
	for i, t := range toks {
		if allDigits(t) {
			toks[i] = stripZeros(t)
		}
	}
	return strings.Join(toks, ".")
}

// rpmVersion is the NEVRA tuple epoch:version-release/arch. A missing epoch
// is 0. https://rpm-software-management.github.io/rpm/manual/versions.html
func rpmVersion(version string) (string, error) {
	ver, arch, ok := strings.Cut(version, "/")
	arch = strings.ToLower(arch)
	if !ok || !rpmArchRE.MatchString(arch) {
		return "", invalid("an rpm version needs an architecture: [epoch:]version-release/architecture")
	}
	epoch := "0"
	if e, rest, has := strings.Cut(ver, ":"); has {
		if !rpmEpochRE.MatchString(e) {
			return "", invalid("not an rpm epoch")
		}
		epoch, ver = stripZeros(e), rest
	}
	v, r, has := strings.Cut(ver, "-")
	if !has || v == "" || r == "" || strings.Contains(r, "-") ||
		!rpmAllowed.MatchString(v) || !rpmAllowed.MatchString(r) {
		return "", invalid("an rpm version is version-release")
	}
	vt, rt := rpmTokens(v), rpmTokens(r)
	if vt == "" || rt == "" {
		return "", invalid("an rpm version is version-release")
	}
	return epoch + ":" + vt + "-" + rt + "/" + arch, nil
}

var ociDigestRE = regexp.MustCompile(`^([a-z0-9]+(?:[.+_-][a-z0-9]+)*):([a-zA-Z0-9=_-]+)$`)

// ociDigest accepts only a digest: a tag can be moved to another manifest,
// so tombstoning one would not stop the content coming back.
// https://github.com/opencontainers/image-spec/blob/main/descriptor.md#digests
func ociDigest(version string) (string, error) {
	m := ociDigestRE.FindStringSubmatch(version)
	if m == nil {
		return "", invalid("not a digest")
	}
	want := map[string]int{"sha256": 64, "sha512": 128}[m[1]]
	if want != 0 {
		if len(m[2]) != want || strings.Trim(m[2], "0123456789abcdef") != "" {
			return "", invalid("malformed %s digest", m[1])
		}
	}
	return m[1] + ":" + m[2], nil
}
