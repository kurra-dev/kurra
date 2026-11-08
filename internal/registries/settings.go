package registries

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// SettingAttestations is a hosted PyPI, npm or Maven registry's policy for
// the build-provenance attestations a publish may carry: PEP 740
// attestations, an npm provenance bundle, a Maven `.sigstore.json`.
const SettingAttestations = "attestations"

// SettingAttestationPublishers lists the signer identities, as patterns, a
// hosted registry accepts a bundle from. Empty accepts any signer.
const SettingAttestationPublishers = "attestation_publishers"

// Bounds on the publisher list, the same as a tenant's, so a settings write
// cannot grow without limit.
const (
	MaxAttestationPublishers      = 200
	MaxAttestationPublisherLength = 256
)

// Attestation policies. A bundle is checked for its signature and certificate
// chain; unless the registry lists attestation_publishers, kurra does not check
// which publisher identity signed, so require-valid shows that a bundle
// verifies, not who published.
const (
	// AttestationsIgnore drops attestations: nothing is stored or verified.
	AttestationsIgnore = "ignore"
	// AttestationsAccept stores the attestations a publish carries and
	// verifies them without blocking the publish (the default).
	AttestationsAccept = "accept"
	// AttestationsRequireValid rejects a publish whose attestations are
	// missing or fail verification.
	AttestationsRequireValid = "require-valid"
)

// AttestationPolicy is the attestation policy in settings, accept when unset.
func AttestationPolicy(settings map[string]any) string {
	if p, _ := settings[SettingAttestations].(string); p != "" {
		return p
	}
	return AttestationsAccept
}

// AttestationPublishers is the attestation_publishers setting: the patterns a
// bundle's signer must match one of, trimmed, empty when unset.
func AttestationPublishers(settings map[string]any) []string {
	var raw []string
	switch list := settings[SettingAttestationPublishers].(type) {
	case []string:
		raw = list
	case []any:
		for _, v := range list {
			if s, ok := v.(string); ok {
				raw = append(raw, s)
			}
		}
	}
	var out []string
	for _, s := range raw {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func validateAttestationPublishers(value any) error {
	var raw []any
	switch list := value.(type) {
	case []any:
		raw = list
	case []string:
		for _, s := range list {
			raw = append(raw, s)
		}
	default:
		return &SettingsError{Key: SettingAttestationPublishers, Message: "must be a list of patterns"}
	}
	if len(raw) > MaxAttestationPublishers {
		return &SettingsError{Key: SettingAttestationPublishers, Message: fmt.Sprintf("may list at most %d patterns", MaxAttestationPublishers)}
	}
	for _, v := range raw {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" || len(s) > MaxAttestationPublisherLength {
			return &SettingsError{Key: SettingAttestationPublishers, Message: fmt.Sprintf("must hold non-empty patterns of at most %d characters", MaxAttestationPublisherLength)}
		}
	}
	return nil
}

// Settings of a hosted Maven registry.
const (
	// SettingVersionPolicy says which versions the registry accepts.
	SettingVersionPolicy = "version_policy"
	// SettingSignaturePolicy says what the registry does with the signatures
	// it is given: the detached signatures (.asc) of files deployed to a hosted
	// Maven registry, and the provenance files (.prov) of charts published to
	// a hosted Helm registry.
	SettingSignaturePolicy = "signature_policy"
)

// Version policies: a release registry rejects -SNAPSHOT versions, a snapshot
// registry rejects every other version and a mixed one (the default) accepts
// both.
const (
	VersionPolicyRelease  = "release"
	VersionPolicySnapshot = "snapshot"
	VersionPolicyMixed    = "mixed"
)

// Signature policies. Verification is against the public keys registered on
// the registry; kurra never signs.
const (
	// SignaturePolicyVerify stores signatures and refuses one that does not
	// verify against a registered key (the default): for Maven, once a file
	// and its .asc are both deployed, a pair that does not verify; for Helm, a
	// chart whose .prov does not verify. A registry with no keys stores them
	// unverified.
	SignaturePolicyVerify = "verify"
	// SignaturePolicyRequire also refuses what has no valid signature: for
	// Maven, it holds a version back until every file of it (except checksums
	// and signatures) has a valid .asc; for Helm, it refuses a chart without a
	// valid .prov.
	SignaturePolicyRequire = "require"
)

// MavenVersionPolicy is the version policy in settings, mixed when unset.
func MavenVersionPolicy(settings map[string]any) string {
	if p, _ := settings[SettingVersionPolicy].(string); p != "" {
		return p
	}
	return VersionPolicyMixed
}

// SignaturePolicy is the signature policy in settings of a hosted Maven or Helm
// registry, verify when unset.
func SignaturePolicy(settings map[string]any) string {
	if p, _ := settings[SettingSignaturePolicy].(string); p != "" {
		return p
	}
	return SignaturePolicyVerify
}

// MavenSignaturePolicy is SignaturePolicy for a hosted Maven registry.
func MavenSignaturePolicy(settings map[string]any) string { return SignaturePolicy(settings) }

// SettingModulePassthrough is a Terraform mirror's policy for module sources
// that are not a plain archive over http(s): a "git::", "hg::", "s3::" or
// "gcs::" source, or one with a "//subdirectory" suffix. Terraform fetches
// those from their own host, so kurra cannot cache them.
const SettingModulePassthrough = "module_passthrough" //nolint:gosec // a setting name, not a credential

// Module passthrough policies.
const (
	// ModulePassthroughAllow hands such a source to the client unchanged
	// (the default).
	ModulePassthroughAllow = "allow"
	// ModulePassthroughBlock answers a module whose source kurra cannot
	// cache with an error, for teams that need every module byte to come
	// through kurra.
	ModulePassthroughBlock = "block"
)

// ModulePassthrough is the module passthrough policy in settings, allow when
// unset.
func ModulePassthrough(settings map[string]any) string {
	if p, _ := settings[SettingModulePassthrough].(string); p != "" {
		return p
	}
	return ModulePassthroughAllow
}

// SettingBlobFetchMode is how a Docker mirror fetches a layer it does not have
// yet. Every layer is fetched once, checked and stored before it is served,
// whatever the setting says; it is kept so registries that set it still
// validate.
const SettingBlobFetchMode = "blob_fetch_mode"

// Blob fetch modes.
const (
	// BlobFetchCacheFirst downloads the layer into storage and runs every
	// check before the first byte reaches the client (the only mode).
	BlobFetchCacheFirst = "cache_first"
	// BlobFetchDirect is retired. It is still accepted, for ever, and means
	// the same as cache_first; a registry that stores it reports cache_first.
	BlobFetchDirect = "direct"
)

// effectiveSettings is settings as a response reports them: a retired value
// is reported as the one it now means. settings itself is never changed.
func effectiveSettings(eco ecosystem.Ecosystem, settings map[string]any) map[string]any {
	if eco != ecosystem.Docker || settings[SettingBlobFetchMode] != BlobFetchDirect {
		return settings
	}
	out := maps.Clone(settings)
	out[SettingBlobFetchMode] = BlobFetchCacheFirst
	return out
}

// SettingBuildInfo is how a Docker mirror reads the build provenance an image
// publishes in its attestation manifest.
const SettingBuildInfo = "build_info"

// Build info modes.
const (
	// BuildInfoAuto is BuildInfoCache for a Docker Hub mirror without a
	// credential, whose pulls share the anonymous limit, and BuildInfoFetch
	// for any other mirror (the default).
	BuildInfoAuto = "auto"
	// BuildInfoFetch reads the provenance from the cache, or fetches it from
	// the upstream when no client has pulled it.
	BuildInfoFetch = "fetch"
	// BuildInfoCache reads the provenance only when a client has pulled it, so
	// it costs the upstream nothing.
	BuildInfoCache = "cache"
	// BuildInfoOff never reads it.
	BuildInfoOff = "off"
)

// BuildInfo is the build info mode in settings, auto when unset.
func BuildInfo(settings map[string]any) string {
	if m, _ := settings[SettingBuildInfo].(string); m != "" {
		return m
	}
	return BuildInfoAuto
}

// Settings of a hosted Docker registry's garbage collection.
const (
	// SettingGCGraceHours is how long a blob nothing refers to is kept
	// before it is deleted. A push that is still under way has until then
	// to refer to the blobs it uploaded.
	SettingGCGraceHours = "gc_grace_hours"
	// SettingUntaggedRetentionDays, when set, removes manifests no tag, index
	// or subject keeps once they were first pushed that many days ago.
	// Unset keeps untagged manifests for ever.
	SettingUntaggedRetentionDays = "untagged_retention_days"
)

// Bounds and default of the garbage collection settings.
const (
	DefaultGCGraceHours = 24
	MinGCGraceHours     = 1
	MaxGCGraceHours     = 720
	MaxUntaggedDays     = 3650
)

// settingInt reads a whole number from a settings value, which is a float64
// after JSON decoding.
func settingInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n == float64(int(n)) {
			return int(n), true
		}
	}
	return 0, false
}

// DockerGCGraceHours is the grace period in settings, 24 hours when unset.
func DockerGCGraceHours(settings map[string]any) int {
	if h, ok := settingInt(settings[SettingGCGraceHours]); ok && h >= MinGCGraceHours {
		return h
	}
	return DefaultGCGraceHours
}

// DockerUntaggedRetentionDays is the untagged cleanup period in settings, 0
// (keep untagged manifests) when unset.
func DockerUntaggedRetentionDays(settings map[string]any) int {
	if d, ok := settingInt(settings[SettingUntaggedRetentionDays]); ok && d > 0 {
		return d
	}
	return 0
}

func validateDockerSettings(kind Kind, settings map[string]any) error {
	for key, value := range settings {
		switch key {
		case SettingBlobFetchMode:
			if kind != KindMirror {
				return &SettingsError{Key: key, Message: "applies to mirror registries only"}
			}
			// direct is retired but still accepted; only cache_first is offered.
			if m, ok := value.(string); !ok || (m != BlobFetchCacheFirst && m != BlobFetchDirect) {
				return &SettingsError{Key: key, Message: "must be " + BlobFetchCacheFirst}
			}
		case SettingBuildInfo:
			if kind != KindMirror {
				return &SettingsError{Key: key, Message: "applies to mirror registries only"}
			}
			switch value {
			case BuildInfoAuto, BuildInfoFetch, BuildInfoCache, BuildInfoOff:
			default:
				return &SettingsError{Key: key, Message: "must be one of " + BuildInfoAuto + ", " + BuildInfoFetch + ", " + BuildInfoCache + ", " + BuildInfoOff}
			}
		case SettingGCGraceHours, SettingUntaggedRetentionDays:
			if err := validateGCSetting(kind, key, value); err != nil {
				return err
			}
		default:
			return &SettingsError{Key: key, Message: "is not a setting of a Docker registry; they are " + SettingBlobFetchMode + " and " + SettingBuildInfo +
				" (mirrors) and " + SettingGCGraceHours + " and " + SettingUntaggedRetentionDays + " (hosted)"}
		}
	}
	return nil
}

// validateGCSetting checks one of the garbage collection settings of a hosted
// registry that keeps its content in the OCI engine.
func validateGCSetting(kind Kind, key string, value any) error {
	if kind != KindHosted {
		return &SettingsError{Key: key, Message: "applies to hosted registries only"}
	}
	n, ok := settingInt(value)
	lo, hi := MinGCGraceHours, MaxGCGraceHours
	if key == SettingUntaggedRetentionDays {
		lo, hi = 1, MaxUntaggedDays
	}
	if !ok || n < lo || n > hi {
		return &SettingsError{Key: key, Message: fmt.Sprintf("must be a whole number from %d to %d", lo, hi)}
	}
	return nil
}

// Settings of a classic Helm mirror, a mirror of a chart repository served as
// an index.yaml.
const (
	// SettingMergePrunedVersions makes the mirror's index also list the
	// chart versions it has cached that the upstream's index no longer
	// lists. Off by default: the index then lists exactly what the upstream
	// lists.
	SettingMergePrunedVersions = "merge_pruned_versions"
	// SettingChartHosts lists the hosts (host or host:port) other than the
	// upstream's own that chart download URLs in the upstream's index may
	// point at. A chart on any other host is not fetched.
	SettingChartHosts = "chart_hosts"
)

// MaxChartHosts bounds the chart_hosts list.
const MaxChartHosts = 32

// HelmMergePrunedVersions reports whether a classic Helm mirror also lists
// cached versions the upstream pruned from its index; false when unset.
func HelmMergePrunedVersions(settings map[string]any) bool {
	on, _ := settings[SettingMergePrunedVersions].(bool)
	return on
}

// HelmChartHosts is the chart_hosts setting, lowercased, empty when unset.
func HelmChartHosts(settings map[string]any) []string {
	var hosts []string
	switch list := settings[SettingChartHosts].(type) {
	case []string:
		hosts = list
	case []any:
		for _, v := range list {
			if s, ok := v.(string); ok {
				hosts = append(hosts, s)
			}
		}
	}
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, strings.ToLower(strings.TrimSpace(h)))
	}
	return out
}

var chartHostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?(:[0-9]{1,5})?$`)

func validateChartHosts(value any) error {
	var raw []any
	switch list := value.(type) {
	case []any:
		raw = list
	case []string:
		for _, s := range list {
			raw = append(raw, s)
		}
	default:
		return &SettingsError{Key: SettingChartHosts, Message: "must be a list of hosts"}
	}
	if len(raw) > MaxChartHosts {
		return &SettingsError{Key: SettingChartHosts, Message: fmt.Sprintf("may list at most %d hosts", MaxChartHosts)}
	}
	for _, v := range raw {
		s, ok := v.(string)
		if !ok || !chartHostPattern.MatchString(strings.ToLower(strings.TrimSpace(s))) {
			return &SettingsError{Key: SettingChartHosts, Message: "must hold hosts such as charts.example.com or charts.example.com:8443, with no scheme or path"}
		}
	}
	return nil
}

// validateHelmSettings accepts "oci" (which makes the registry an OCI registry
// on its own hostname, fixed at creation), for a hosted registry the garbage
// collection settings of its OCI content and its signature policy, and for a
// classic mirror merge_pruned_versions and chart_hosts.
func validateHelmSettings(kind Kind, settings map[string]any) error {
	oci, _ := settings[SettingHelmOCI].(bool)
	for key, value := range settings {
		switch key {
		case SettingHelmOCI:
			if _, ok := value.(bool); !ok {
				return &SettingsError{Key: key, Message: "must be true or false"}
			}
		case SettingGCGraceHours, SettingUntaggedRetentionDays:
			if err := validateGCSetting(kind, key, value); err != nil {
				return err
			}
		case SettingSignaturePolicy:
			if kind != KindHosted {
				return &SettingsError{Key: key, Message: "applies to hosted registries only"}
			}
			if p, ok := value.(string); !ok || (p != SignaturePolicyVerify && p != SignaturePolicyRequire) {
				return &SettingsError{Key: key, Message: "must be one of " + SignaturePolicyVerify + ", " + SignaturePolicyRequire}
			}
		case SettingMergePrunedVersions, SettingChartHosts:
			if kind != KindMirror || oci {
				return &SettingsError{Key: key, Message: "applies to classic Helm mirror registries only (a mirror without " + SettingHelmOCI + ")"}
			}
			if key == SettingChartHosts {
				if err := validateChartHosts(value); err != nil {
					return err
				}
			} else if _, ok := value.(bool); !ok {
				return &SettingsError{Key: key, Message: "must be true or false"}
			}
		default:
			return &SettingsError{Key: key, Message: "is not a setting of a Helm registry; they are " + SettingHelmOCI +
				", for classic mirrors " + SettingMergePrunedVersions + " and " + SettingChartHosts +
				", and for hosted registries " + SettingGCGraceHours + ", " + SettingUntaggedRetentionDays + " and " + SettingSignaturePolicy}
		}
	}
	return nil
}

func validateTerraformSettings(kind Kind, settings map[string]any) error {
	for key, value := range settings {
		switch {
		case key != SettingModulePassthrough:
			return &SettingsError{Key: key, Message: "is not a setting of a Terraform registry; the only one is " + SettingModulePassthrough}
		case kind != KindMirror:
			return &SettingsError{Key: key, Message: "applies to mirror registries only"}
		}
		if p, ok := value.(string); !ok || (p != ModulePassthroughAllow && p != ModulePassthroughBlock) {
			return &SettingsError{Key: key, Message: "must be one of " + ModulePassthroughAllow + ", " + ModulePassthroughBlock}
		}
	}
	return nil
}

func validateMavenSettings(kind Kind, settings map[string]any) error {
	allowed := map[string][]string{
		SettingVersionPolicy:   {VersionPolicyRelease, VersionPolicySnapshot, VersionPolicyMixed},
		SettingSignaturePolicy: {SignaturePolicyVerify, SignaturePolicyRequire},
		SettingAttestations:    attestationPolicies,
	}
	for key, value := range settings {
		values, known := allowed[key]
		switch {
		case kind != KindHosted && (known || key == SettingAttestationPublishers):
			return &SettingsError{Key: key, Message: "applies to hosted registries only"}
		case kind != KindHosted:
			continue
		case key == SettingAttestationPublishers:
			if err := validateAttestationPublishers(value); err != nil {
				return err
			}
			continue
		case !known:
			return &SettingsError{Key: key, Message: "is not a setting of a hosted Maven registry; they are " + SettingVersionPolicy + ", " + SettingSignaturePolicy + ", " + SettingAttestations + " and " + SettingAttestationPublishers}
		}
		if p, ok := value.(string); !ok || !slices.Contains(values, p) {
			return &SettingsError{Key: key, Message: "must be one of " + strings.Join(values, ", ")}
		}
	}
	return nil
}

// SettingSigning is a hosted RPM registry's repository signing mode.
const SettingSigning = "signing"

// Signing modes. kurra never signs: with tenant signing the tenant signs the
// generated repomd.xml itself and uploads the signature.
const (
	// SigningNone serves repomd.xml unsigned as soon as it is generated (the
	// default). Clients keep repo_gpgcheck off for the repository.
	SigningNone = "none"
	// SigningTenant holds every new repomd.xml back until the tenant uploads
	// a signature of it that verifies against a key registered on the
	// registry, then serves the pair.
	SigningTenant = "tenant"
)

// RPMSigning is the signing mode in settings, none when unset.
func RPMSigning(settings map[string]any) string {
	if m, _ := settings[SettingSigning].(string); m != "" {
		return m
	}
	return SigningNone
}

// A SUSE or openSUSE release is a product, written as OSV writes it
// ("SUSE:Linux Enterprise Module for Basesystem 15 SP5", "openSUSE:Leap 15.6").
// A package is matched against the entry for exactly that product.
var rpmOSVRelease = regexp.MustCompile(`^((Rocky Linux|AlmaLinux):[0-9]{1,2}|SUSE:[A-Za-z0-9][A-Za-z0-9 ._,:/()+-]{0,120}|openSUSE:[A-Za-z0-9][A-Za-z0-9 .]{0,60})$`)

func validateRPMSettings(kind Kind, settings map[string]any) error {
	for key, value := range settings {
		if key == SettingOSVRelease {
			if kind != KindMirror {
				return &SettingsError{Key: key, Message: "applies to mirror registries only"}
			}
			if s, ok := value.(string); !ok || !rpmOSVRelease.MatchString(s) {
				return &SettingsError{Key: key, Message: "must be a Rocky Linux, AlmaLinux, SUSE or openSUSE release such as Rocky Linux:9 or openSUSE:Leap 15.6"}
			}
			continue
		}
		switch {
		case key != SettingSigning:
			return &SettingsError{Key: key, Message: "is not a setting of an RPM registry; they are " + SettingSigning + " (hosted) and " + SettingOSVRelease + " (mirror)"}
		case kind != KindHosted:
			return &SettingsError{Key: key, Message: "applies to hosted registries only"}
		}
		if m, ok := value.(string); !ok || (m != SigningNone && m != SigningTenant) {
			return &SettingsError{Key: key, Message: "must be one of " + SigningNone + ", " + SigningTenant}
		}
	}
	return nil
}

// Settings of a hosted apt registry. signing is SettingSigning, as for RPM:
// with tenant signing a generated Release file is served only once the tenant
// uploads a signature of it.
const (
	// SettingAptArchitectures lists architectures every suite of the registry
	// declares and gets an index for, even before a package of that
	// architecture is listed in it. Without it a suite declares the
	// architectures of the packages it lists, and architecture-independent
	// ("all") packages have nowhere to be found by a client of another one.
	SettingAptArchitectures = "architectures"
	// SettingAptOrigin and SettingAptLabel are the Origin and Label fields of
	// every Release file. They default to the registry's slug. apt asks for
	// confirmation when they change, so they should stay the same.
	SettingAptOrigin = "origin"
	SettingAptLabel  = "label"
	// SettingAptValidUntilDays gives every Release file a Valid-Until field
	// that many days after its Date, so a repository that stops being
	// re-signed stops being trusted by its clients. Unset, a Release file
	// does not expire.
	SettingAptValidUntilDays = "valid_until_days"
)

// Bounds of the apt settings.
const (
	MaxAptArchitectures     = 32
	MaxAptValidUntilDays    = 365
	maxAptOriginLabelLength = 100
)

var aptArchitecture = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// AptSigning is the signing mode in settings, none when unset.
func AptSigning(settings map[string]any) string { return RPMSigning(settings) }

// AptArchitectures is the declared architectures in settings, nil when unset.
func AptArchitectures(settings map[string]any) []string {
	var out []string
	switch v := settings[SettingAptArchitectures].(type) {
	case []string:
		out = append(out, v...)
	case []any:
		for _, a := range v {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// AptValidUntilDays is the Valid-Until period in settings, 0 when unset.
func AptValidUntilDays(settings map[string]any) int {
	n, _ := settingInt(settings[SettingAptValidUntilDays])
	return n
}

// AptOriginLabel returns the Origin and Label of a hosted apt registry's
// Release files.
func AptOriginLabel(reg Registry) (origin, label string) {
	origin, label = reg.Slug, reg.Slug
	if s, _ := reg.Settings[SettingAptOrigin].(string); s != "" {
		origin = s
	}
	if s, _ := reg.Settings[SettingAptLabel].(string); s != "" {
		label = s
	}
	return origin, label
}

// SettingOSVRelease is the release a distro mirror serves, written as OSV
// writes its ecosystem ("Debian:12"). Cached packages are matched against the
// advisories for that release only; without it they are not checked.
const SettingOSVRelease = "osv_release"

// An Ubuntu release is written as OSV writes it: "Ubuntu:22.04:LTS", and
// "Ubuntu:Pro:22.04:LTS" for the Ubuntu Pro (ESM) pockets, a release of their
// own.
var aptOSVRelease = regexp.MustCompile(`^(Debian:[0-9]{1,2}|Ubuntu:(Pro:)?[0-9]{2}\.[0-9]{2}(:LTS)?)$`)

// OSVRelease is the OSV release in settings, "" when unset.
func OSVRelease(settings map[string]any) string {
	s, _ := settings[SettingOSVRelease].(string)
	return s
}

func validateAptSettings(kind Kind, settings map[string]any) error {
	for key, value := range settings {
		if key == SettingOSVRelease {
			if kind != KindMirror {
				return &SettingsError{Key: key, Message: "applies to mirror registries only"}
			}
			if s, ok := value.(string); !ok || !aptOSVRelease.MatchString(s) {
				return &SettingsError{Key: key, Message: "must be a Debian or Ubuntu release such as Debian:12 or Ubuntu:22.04:LTS"}
			}
			continue
		}
		if kind != KindHosted {
			return &SettingsError{Key: key, Message: "applies to hosted registries only"}
		}
		switch key {
		case SettingSigning:
			if m, ok := value.(string); !ok || (m != SigningNone && m != SigningTenant) {
				return &SettingsError{Key: key, Message: "must be one of " + SigningNone + ", " + SigningTenant}
			}
		case SettingAptOrigin, SettingAptLabel:
			s, ok := value.(string)
			if !ok || s == "" || len(s) > maxAptOriginLabelLength || strings.ContainsAny(s, "\r\n") {
				return &SettingsError{Key: key, Message: fmt.Sprintf("must be text of 1 to %d characters on one line", maxAptOriginLabelLength)}
			}
		case SettingAptValidUntilDays:
			n, ok := settingInt(value)
			if !ok || n < 1 || n > MaxAptValidUntilDays {
				return &SettingsError{Key: key, Message: fmt.Sprintf("must be a whole number of days from 1 to %d", MaxAptValidUntilDays)}
			}
		case SettingAptArchitectures:
			var list []string
			switch v := value.(type) {
			case []string:
				list = v
			case []any:
				for _, a := range v {
					s, ok := a.(string)
					if !ok {
						return &SettingsError{Key: key, Message: "must be a list of architecture names"}
					}
					list = append(list, s)
				}
			default:
				return &SettingsError{Key: key, Message: "must be a list of architecture names"}
			}
			if len(list) > MaxAptArchitectures {
				return &SettingsError{Key: key, Message: fmt.Sprintf("lists more than %d architectures", MaxAptArchitectures)}
			}
			for _, a := range list {
				if !aptArchitecture.MatchString(a) || a == "all" || a == "source" || a == "any" {
					return &SettingsError{Key: key, Message: "must be concrete architecture names such as amd64 or arm64"}
				}
			}
		default:
			return &SettingsError{Key: key, Message: "is not a setting of an apt registry; they are " + SettingSigning + ", " +
				SettingAptArchitectures + ", " + SettingAptOrigin + ", " + SettingAptLabel + " and " + SettingAptValidUntilDays + " (hosted)"}
		}
	}
	return nil
}

// Settings of an apk registry. signing is SettingSigning, as for RPM: with
// tenant signing a generated APKINDEX is served only once the tenant uploads
// a signature of it. A list left empty or unset on a mirror serves anything.
const (
	// SettingApkBranches lists the Alpine branches (v3.20, edge) a mirror
	// serves.
	SettingApkBranches = "branches"
	// SettingApkRepositories lists the repositories (main, community) a
	// mirror serves, or the ones a hosted registry has.
	SettingApkRepositories = "repositories"
	// SettingApkArchitectures lists the architectures a mirror serves, or a
	// hosted registry accepts and indexes.
	SettingApkArchitectures = "architectures"
)

// Bounds and defaults of the apk settings.
const (
	MaxApkListEntries = 32
	// DefaultApkRepository is the repository a hosted registry has when
	// repositories is unset.
	DefaultApkRepository = "main"
)

// DefaultApkArchitectures are the architectures a hosted registry accepts
// when architectures is unset.
var DefaultApkArchitectures = []string{"x86_64", "aarch64"}

var (
	apkArchitecture = regexp.MustCompile(`^[a-z0-9_]{1,31}$`)
	apkName         = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
)

// ApkSigning is the signing mode in settings, none when unset.
func ApkSigning(settings map[string]any) string { return RPMSigning(settings) }

// ApkBranches is the branch allowlist in settings, nil (any) when unset.
func ApkBranches(settings map[string]any) []string {
	return stringList(settings[SettingApkBranches])
}

// ApkMirrorRepositories is a mirror's repository allowlist, nil (any) when
// unset.
func ApkMirrorRepositories(settings map[string]any) []string {
	return stringList(settings[SettingApkRepositories])
}

// ApkMirrorArchitectures is a mirror's architecture allowlist, nil (any) when
// unset.
func ApkMirrorArchitectures(settings map[string]any) []string {
	return stringList(settings[SettingApkArchitectures])
}

// ApkHostedRepositories is the repositories of a hosted registry, main when
// unset.
func ApkHostedRepositories(settings map[string]any) []string {
	if l := stringList(settings[SettingApkRepositories]); len(l) > 0 {
		return l
	}
	return []string{DefaultApkRepository}
}

// ApkHostedArchitectures is the architectures a hosted registry accepts,
// DefaultApkArchitectures when unset.
func ApkHostedArchitectures(settings map[string]any) []string {
	if l := stringList(settings[SettingApkArchitectures]); len(l) > 0 {
		return l
	}
	return slices.Clone(DefaultApkArchitectures)
}

// stringList reads a list of strings from a settings value.
func stringList(v any) []string {
	var out []string
	switch list := v.(type) {
	case []string:
		out = append(out, list...)
	case []any:
		for _, a := range list {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// validateStringList checks value is a list of at most MaxApkListEntries
// entries that each match pattern.
func validateStringList(key string, value any, pattern *regexp.Regexp, what, example string) error {
	var list []string
	switch v := value.(type) {
	case []string:
		list = v
	case []any:
		for _, a := range v {
			s, ok := a.(string)
			if !ok {
				return &SettingsError{Key: key, Message: "must be a list of " + what}
			}
			list = append(list, s)
		}
	default:
		return &SettingsError{Key: key, Message: "must be a list of " + what}
	}
	if len(list) > MaxApkListEntries {
		return &SettingsError{Key: key, Message: fmt.Sprintf("lists more than %d entries", MaxApkListEntries)}
	}
	for _, s := range list {
		if !pattern.MatchString(s) {
			return &SettingsError{Key: key, Message: "must hold only lowercase " + what + " such as " + example}
		}
	}
	return nil
}

func validateApkSettings(kind Kind, settings map[string]any) error {
	for key, value := range settings {
		switch key {
		case SettingSigning:
			if kind != KindHosted {
				return &SettingsError{Key: key, Message: "applies to hosted registries only"}
			}
			if m, ok := value.(string); !ok || (m != SigningNone && m != SigningTenant) {
				return &SettingsError{Key: key, Message: "must be one of " + SigningNone + ", " + SigningTenant}
			}
		case SettingApkBranches:
			if kind != KindMirror {
				return &SettingsError{Key: key, Message: "applies to mirror registries only"}
			}
			if err := validateStringList(key, value, apkName, "branch names", "v3.20 or edge"); err != nil {
				return err
			}
		case SettingApkRepositories:
			if err := validateStringList(key, value, apkName, "repository names", "main or community"); err != nil {
				return err
			}
		case SettingApkArchitectures:
			if err := validateStringList(key, value, apkArchitecture, "architecture names", "x86_64 or aarch64"); err != nil {
				return err
			}
		default:
			return &SettingsError{Key: key, Message: "is not a setting of an apk registry; they are " + SettingApkRepositories + " and " +
				SettingApkArchitectures + ", " + SettingApkBranches + " (mirrors) and " + SettingSigning + " (hosted)"}
		}
	}
	return nil
}

// SettingsError is a settings object the registry's ecosystem and kind do not
// accept.
type SettingsError struct {
	Key     string
	Message string
}

func (e *SettingsError) Error() string { return fmt.Sprintf("settings.%s %s", e.Key, e.Message) }

// ValidateSettings checks the settings of a registry of the given ecosystem
// and kind. delivery_mode is checked first, the same way for every
// ecosystem, and is not seen by the ecosystem's own validator, which checks
// the values. Last, every key must be one the ecosystem has for this kind of
// registry (see SettingKeys); any other is refused, so an ecosystem with no
// settings of its own accepts nothing but delivery_mode. An ecosystem the
// package does not know is an error that is not a *SettingsError.
func ValidateSettings(ecosystem ecosystem.Ecosystem, kind Kind, settings map[string]any) error {
	if value, set := settings[SettingDeliveryMode]; set {
		addressing, _ := AddressingFor(ecosystem, settings)
		if err := validateDeliverySetting(ecosystem, kind, addressing, value); err != nil {
			return err
		}
		settings = maps.Clone(settings)
		delete(settings, SettingDeliveryMode)
	}
	if err := validateEcosystemSettings(ecosystem, kind, settings); err != nil {
		return err
	}
	return validateSettingKeys(ecosystem, kind, settings)
}

func validateEcosystemSettings(eco ecosystem.Ecosystem, kind Kind, settings map[string]any) error {
	switch eco {
	case ecosystem.Maven:
		return validateMavenSettings(kind, settings)
	case ecosystem.Terraform:
		return validateTerraformSettings(kind, settings)
	case ecosystem.Docker:
		return validateDockerSettings(kind, settings)
	case ecosystem.Helm:
		return validateHelmSettings(kind, settings)
	case ecosystem.RPM:
		return validateRPMSettings(kind, settings)
	case ecosystem.Apt:
		return validateAptSettings(kind, settings)
	case ecosystem.Apk:
		return validateApkSettings(kind, settings)
	case ecosystem.PyPI:
		return validateAttestationSettings("PyPI", kind, settings)
	case ecosystem.NPM:
		return validateAttestationSettings("npm", kind, settings)
	case ecosystem.Cargo, ecosystem.NuGet, ecosystem.Go, ecosystem.Composer, ecosystem.RubyGems, ecosystem.Homebrew:
		return nil
	default:
		return fmt.Errorf("registries: no settings rules for ecosystem %q", eco)
	}
}

var attestationPolicies = []string{AttestationsIgnore, AttestationsAccept, AttestationsRequireValid}

// validateAttestationSettings checks the settings of a registry whose only
// settings are its attestation policy and the publishers it allows, and only
// when it is hosted.
func validateAttestationSettings(name string, kind Kind, settings map[string]any) error {
	if kind != KindHosted {
		for _, key := range []string{SettingAttestations, SettingAttestationPublishers} {
			if _, set := settings[key]; set {
				return &SettingsError{Key: key, Message: "applies to hosted registries only"}
			}
		}
		return nil
	}
	for key, value := range settings {
		switch key {
		case SettingAttestations:
			if p, ok := value.(string); !ok || !slices.Contains(attestationPolicies, p) {
				return &SettingsError{Key: key, Message: "must be one of " + strings.Join(attestationPolicies, ", ")}
			}
		case SettingAttestationPublishers:
			if err := validateAttestationPublishers(value); err != nil {
				return err
			}
		default:
			return &SettingsError{Key: key, Message: "is not a setting of a hosted " + name + " registry; they are " + SettingAttestations + " and " + SettingAttestationPublishers}
		}
	}
	return nil
}
