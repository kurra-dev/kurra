package registries

import (
	"fmt"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// SettingDeliveryMode is how a registry delivers artifact bytes to clients.
// The same key is a tenant and organization setting, which registries
// without their own value inherit.
const SettingDeliveryMode = "delivery_mode"

// Delivery modes.
const (
	// DeliveryProxy streams every byte through kurra (the default). It works
	// on any network, because clients only ever talk to kurra.
	DeliveryProxy = "proxy"
	// DeliveryRedirect answers a GET for a large artifact file with a 307 to
	// a short-lived presigned URL on the tenant's storage, where the
	// ecosystem's clients handle that. Everything else still streams.
	// Clients must be able to reach the storage endpoint over https.
	DeliveryRedirect = "redirect"
)

// Where an effective delivery mode came from.
const (
	DeliverySourceRegistry = "registry"
	DeliverySourceTenant   = "tenant"
	DeliverySourceDefault  = "default"
)

// RouteClass is a kind of route a registry serves, for the delivery
// decision. Only RouteArtifact may redirect.
type RouteClass string

const (
	// RouteArtifact is an immutable package file: a blob, a wheel, a
	// tarball, a jar. It may redirect when the capability allows.
	RouteArtifact RouteClass = "artifact"
	// RouteMetadata is an index, a manifest, a checksum sidecar or a
	// signature. It always streams: clients need kurra's view of it, and it
	// is small.
	RouteMetadata RouteClass = "metadata"
)

// DeliveryCapability is what an ecosystem and kind of registry can do with
// the redirect delivery mode, as its clients behave.
type DeliveryCapability struct {
	// Redirect reports whether redirect is possible at all. False means
	// proxy only, for the reason in ProxyOnlyReason.
	Redirect        bool   `json:"redirect"`
	ProxyOnlyReason string `json:"proxy_only_reason,omitempty"`
	// RedirectableRoutes describes the routes that redirect in redirect
	// mode; every other route of the registry always streams.
	RedirectableRoutes []string `json:"redirectable_routes,omitempty"`
	// AlwaysProxied describes what never redirects, even in redirect mode.
	AlwaysProxied []string `json:"always_proxied,omitempty"`
	// Warnings are what an admin should know before choosing redirect.
	Warnings []string `json:"warnings,omitempty"`
} //@name DeliveryCapability

// Reasons and warnings shown with a capability.
const (
	httpsStorageWarning = "Clients refuse to follow a redirect from https to plain http, so the storage public endpoint must use https."
	noHashAnchorWarning = "kurra gives clients no checksum to verify these files against, so their integrity rests on trusting the bucket."
)

// variantHelmClassic and variantHelmOCI tell a classic chart repository from
// an OCI one; every other ecosystem has a single variant ("").
const (
	variantHelmClassic = "classic"
	variantHelmOCI     = "oci"
)

type deliveryKey struct {
	ecosystem ecosystem.Ecosystem
	kind      Kind
	variant   string
}

// deliveryCapabilities is the one table of what redirects, per ecosystem,
// kind and variant. Client behaviour behind each entry is verified by the
// real-client matrix (tests/scripts/matrix).
var deliveryCapabilities = func() map[deliveryKey]DeliveryCapability {
	both := func(ecosystem ecosystem.Ecosystem, variant string, c DeliveryCapability) map[deliveryKey]DeliveryCapability {
		return map[deliveryKey]DeliveryCapability{
			{ecosystem, KindMirror, variant}: c,
			{ecosystem, KindHosted, variant}: c,
		}
	}
	oci := DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"blobs (/v2/<repository>/blobs/<digest>)"},
		AlwaysProxied:      []string{"manifests and tags"},
	}
	table := map[deliveryKey]DeliveryCapability{}
	add := func(m map[deliveryKey]DeliveryCapability) {
		for k, v := range m {
			table[k] = v
		}
	}
	add(both(ecosystem.Docker, "", oci))
	add(both(ecosystem.Helm, variantHelmOCI, oci))
	add(both(ecosystem.Helm, variantHelmClassic, DeliveryCapability{
		ProxyOnlyReason: "Helm sends its credentials again to a redirect target on the same host and another port, and does not check a chart's digest, so classic chart repositories always stream through kurra.",
	}))
	add(both(ecosystem.PyPI, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"wheel and sdist files"},
		AlwaysProxied:      []string{"simple index pages", ".metadata files", "provenance"},
	}))
	add(both(ecosystem.NPM, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"package tarballs (<name>/-/<file>.tgz)"},
		AlwaysProxied:      []string{"package documents", "tarballs requested by Yarn 1 (classic), which would send its registry token to storage"},
	}))
	add(both(ecosystem.Maven, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"jars and other artifact files"},
		AlwaysProxied:      []string{"checksum files (.sha1, .md5, .sha256, .sha512)", "signatures (.asc)", "POMs", "maven-metadata.xml"},
	}))
	add(both(ecosystem.NuGet, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{".nupkg packages"},
		AlwaysProxied:      []string{".nuspec files", "service index and registration pages"},
		Warnings:           []string{noHashAnchorWarning},
	}))
	add(both(ecosystem.Cargo, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"crate downloads (.crate)"},
		AlwaysProxied:      []string{"the index"},
	}))
	table[deliveryKey{ecosystem.Go, KindMirror, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"module zips (@v/<version>.zip)"},
		AlwaysProxied:      []string{".info, .mod, list and latest", "checksum database requests"},
		Warnings:           []string{httpsStorageWarning},
	}
	table[deliveryKey{ecosystem.Go, KindHosted, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"module zips (@v/<version>.zip)"},
		AlwaysProxied:      []string{".info, .mod, list and latest"},
		Warnings: []string{httpsStorageWarning,
			"Hosted modules are not in the public checksum database, so the go command has no checksum to verify a redirected zip against."},
	}
	add(both(ecosystem.RubyGems, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"gem files (gems/*.gem)"},
		AlwaysProxied:      []string{"the compact index and specs"},
	}))
	table[deliveryKey{ecosystem.Composer, KindMirror, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"dist archives"},
		AlwaysProxied:      []string{"package metadata"},
		Warnings:           []string{"Mirrored package metadata often carries no dist checksum, so a redirected dist's integrity rests on trusting the bucket."},
	}
	table[deliveryKey{ecosystem.Composer, KindHosted, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"dist archives"},
		AlwaysProxied:      []string{"package metadata"},
	}
	add(both(ecosystem.Terraform, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"provider zips", "module archives"},
		AlwaysProxied:      []string{"SHA256SUMS and their signatures", "version listings and discovery"},
	}))
	table[deliveryKey{ecosystem.Apt, KindMirror, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"package files in pool/ (.deb)"},
		AlwaysProxied:      []string{"dists/, Release files and by-hash indexes"},
		Warnings: []string{httpsStorageWarning,
			"A mirror with a package deny list still streams .deb files, because kurra reads each package's control file before serving it."},
	}
	table[deliveryKey{ecosystem.Apt, KindHosted, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"package files in pool/ (.deb)"},
		AlwaysProxied:      []string{"dists/, Release files and by-hash indexes"},
		Warnings:           []string{httpsStorageWarning},
	}
	add(both(ecosystem.RPM, "", DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"package files (.rpm, .drpm)"},
		AlwaysProxied:      []string{"repodata"},
	}))
	add(both(ecosystem.Apk, "", DeliveryCapability{
		ProxyOnlyReason: "apk-tools sends its credentials again to the redirect target, which object storage rejects, so apk registries always stream through kurra.",
	}))
	table[deliveryKey{ecosystem.Homebrew, KindMirror, ""}] = DeliveryCapability{
		Redirect:           true,
		RedirectableRoutes: []string{"bottles (blobs/<digest>)"},
		AlwaysProxied:      []string{"bottle indexes (manifests/<tag>)"},
	}
	return table
}()

// deliveryVariant is the variant a registry of ecosystem with addressing
// belongs to.
func deliveryVariant(eco ecosystem.Ecosystem, addressing Addressing) string {
	if eco != ecosystem.Helm {
		return ""
	}
	if addressing == AddressingHostname {
		return variantHelmOCI
	}
	return variantHelmClassic
}

// DeliveryCapabilityFor is the delivery capability of a registry of
// ecosystem, kind and addressing. ok is false for an ecosystem the table
// doesn't know, which the parity test forbids.
func DeliveryCapabilityFor(ecosystem ecosystem.Ecosystem, kind Kind, addressing Addressing) (DeliveryCapability, bool) {
	c, ok := deliveryCapabilities[deliveryKey{ecosystem, kind, deliveryVariant(ecosystem, addressing)}]
	return c, ok
}

// DeliveryCapabilityEntry is one row of the capability table.
type DeliveryCapabilityEntry struct {
	Ecosystem  ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	Kind       Kind                `json:"kind"`
	Addressing Addressing          `json:"addressing"`
	Capability DeliveryCapability  `json:"capability"`
} //@name DeliveryCapabilityEntry

// DeliveryCapabilities lists the capability of every ecosystem, kind and
// addressing a registry can have, in Ecosystems order.
func DeliveryCapabilities() []DeliveryCapabilityEntry {
	var out []DeliveryCapabilityEntry
	for _, eco := range Ecosystems {
		addressings := []Addressing{}
		if eco == ecosystem.Helm {
			addressings = append(addressings, AddressingPath, AddressingHostname)
		} else {
			a, _ := AddressingFor(eco, nil)
			addressings = append(addressings, a)
		}
		for _, kind := range KindsFor(eco) {
			for _, a := range addressings {
				if c, ok := DeliveryCapabilityFor(eco, kind, a); ok {
					out = append(out, DeliveryCapabilityEntry{Ecosystem: eco, Kind: kind, Addressing: a, Capability: c})
				}
			}
		}
	}
	return out
}

// DeliveryMode is the delivery mode set in settings and whether it is set.
func DeliveryMode(settings map[string]any) (string, bool) {
	m, ok := settings[SettingDeliveryMode].(string)
	return m, ok && m != ""
}

// ValidDeliveryMode reports whether mode is a delivery mode.
func ValidDeliveryMode(mode string) bool {
	return mode == DeliveryProxy || mode == DeliveryRedirect
}

// validateDeliverySetting checks the delivery_mode of a registry's settings,
// if present: a known mode, and redirect only where the capability allows.
func validateDeliverySetting(ecosystem ecosystem.Ecosystem, kind Kind, addressing Addressing, value any) error {
	mode, ok := value.(string)
	if !ok || !ValidDeliveryMode(mode) {
		return &SettingsError{Key: SettingDeliveryMode, Message: "must be one of " + DeliveryProxy + ", " + DeliveryRedirect}
	}
	if mode != DeliveryRedirect {
		return nil
	}
	c, known := DeliveryCapabilityFor(ecosystem, kind, addressing)
	if !known {
		return &SettingsError{Key: SettingDeliveryMode, Message: "has no redirect support for this registry"}
	}
	if !c.Redirect {
		return &SettingsError{Key: SettingDeliveryMode, Message: "can't be " + DeliveryRedirect + ": " + c.ProxyOnlyReason}
	}
	return nil
}

// EffectiveDelivery is how a registry actually delivers, and why.
type EffectiveDelivery struct {
	// Mode is the configured mode: the registry's own, else the tenant's,
	// else proxy.
	Mode string `json:"mode"`
	// Source says where Mode came from: registry, tenant or default.
	Source string `json:"source"`
	// Effective is what is used: Mode, unless that is redirect and the
	// registry or its storage can't, in which case proxy.
	Effective string `json:"effective"`
	// Reason explains an Effective that differs from Mode.
	Reason string `json:"reason,omitempty"`
} //@name RegistryDelivery

// EffectiveDeliveryMode resolves a registry's delivery mode: its own
// setting (which always wins, in both directions), else the tenant's
// effective delivery_mode (an organization value wins over a tenant one
// there), else proxy. The effective mode falls back to proxy, with a
// reason, when redirect is configured but the registry's clients or the
// tenant's storage can't do it.
func EffectiveDeliveryMode(reg Registry, tenantSettings map[string]any, storeCanPresign bool) EffectiveDelivery {
	d := EffectiveDelivery{Mode: DeliveryProxy, Source: DeliverySourceDefault}
	if m, ok := DeliveryMode(reg.Settings); ok && ValidDeliveryMode(m) {
		d.Mode, d.Source = m, DeliverySourceRegistry
	} else if m, ok := DeliveryMode(tenantSettings); ok && ValidDeliveryMode(m) {
		d.Mode, d.Source = m, DeliverySourceTenant
	}
	d.Effective = d.Mode
	if d.Mode != DeliveryRedirect {
		return d
	}
	c, known := DeliveryCapabilityFor(reg.Ecosystem, reg.Kind, reg.Addressing)
	switch {
	case !known || !c.Redirect:
		d.Effective = DeliveryProxy
		d.Reason = "This registry always streams through kurra"
		if c.ProxyOnlyReason != "" {
			d.Reason = c.ProxyOnlyReason
		}
	case !storeCanPresign:
		d.Effective = DeliveryProxy
		d.Reason = "This tenant's bucket has no public endpoint for clients to download from, so downloads stream through kurra."
	}
	return d
}

// clientException is a client that is always streamed to on a registry of
// one ecosystem, whatever the registry's delivery mode.
type clientException struct {
	ecosystem ecosystem.Ecosystem
	// userAgentPrefix identifies the client by the start of its User-Agent.
	userAgentPrefix string
	reason          string
}

// clientExceptions are the clients a redirect would harm.
//
// Yarn 1 (classic) sends its registry token with every request it makes for
// a registry tarball, the one that follows a redirect to another host
// included. A presigned URL would reach storage together with the
// developer's kurra token: storage and any proxy in front of it would log
// the token, and S3 refuses a request that is authenticated twice (by the
// URL's signature and by the header). Yarn 2 and later, npm and pnpm drop the
// header on the other host.
var clientExceptions = []clientException{
	{
		ecosystem:       ecosystem.NPM,
		userAgentPrefix: "yarn/1.",
		reason:          "Yarn 1 sends its registry token to a redirect target, so kurra streams to it.",
	},
}

// ClientAlwaysStreamed reports whether the client that sent userAgent is
// always streamed to on a registry of ecosystem, and why.
func ClientAlwaysStreamed(ecosystem ecosystem.Ecosystem, userAgent string) (string, bool) {
	for _, e := range clientExceptions {
		if e.ecosystem == ecosystem && strings.HasPrefix(userAgent, e.userAgentPrefix) {
			return e.reason, true
		}
	}
	return "", false
}

// RedirectsRequest is the per-request delivery decision: the registry's
// effective delivery mode is redirect and the client is not one that is
// always streamed to. Whether the object is large enough and the store can
// presign is checked where the object is resolved.
func RedirectsRequest(reg Registry, tenantSettings map[string]any, userAgent string) bool {
	if EffectiveDeliveryMode(reg, tenantSettings, true).Effective != DeliveryRedirect {
		return false
	}
	_, streamed := ClientAlwaysStreamed(reg.Ecosystem, userAgent)
	return !streamed
}

// deliveryWarning is the warning for configured redirect delivery that isn't
// used.
func deliveryWarning(d EffectiveDelivery) string {
	if d.Mode == DeliveryRedirect && d.Effective != DeliveryRedirect {
		return fmt.Sprintf("Delivery mode is redirect but downloads are proxied: %s", d.Reason)
	}
	return ""
}
