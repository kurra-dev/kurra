// Package ecosystem is the one list of the package ecosystems kurra serves,
// and the data that varies per ecosystem and is shared by several packages:
// how its registries are addressed, which OSV families describe it, and
// whether a tenant can host it. It imports nothing from kurra, so any package
// can depend on it.
//
// Behaviour does not live here: version comparators, name canonicalisers,
// permission maps and handlers stay with the packages that own them.
package ecosystem

import "slices"

// Ecosystem identifies a package ecosystem by its stable wire value: the
// string stored in the database, sent in JSON and used in storage keys and
// metric attributes.
type Ecosystem string

// The ecosystem identifiers. They match the internal/registry adapter names,
// except OCI, which kurra calls "docker".
const (
	NPM       Ecosystem = "npm"
	PyPI      Ecosystem = "pypi"
	Maven     Ecosystem = "maven"
	NuGet     Ecosystem = "nuget"
	Go        Ecosystem = "go"
	Cargo     Ecosystem = "cargo"
	RubyGems  Ecosystem = "rubygems"
	Composer  Ecosystem = "composer"
	Terraform Ecosystem = "terraform"
	Apt       Ecosystem = "apt"
	RPM       Ecosystem = "rpm"
	Apk       Ecosystem = "apk"
	Docker    Ecosystem = "docker"
	Helm      Ecosystem = "helm"
	Homebrew  Ecosystem = "homebrew"
)

// HostnameMode is whether an ecosystem's registries get a host of their own
// rather than a path prefix on the API host.
type HostnameMode uint8

const (
	// HostnameNever means every registry is served under a path prefix.
	HostnameNever HostnameMode = iota
	// HostnameAlways means every registry has a host of its own: OCI fixes
	// /v2/ at the host root and Terraform discovery is per host.
	HostnameAlways
	// HostnamePerRegistry means each registry's settings decide. Helm is
	// hostname-addressed when it is an OCI registry and path-addressed when
	// it is a classic chart repository.
	HostnamePerRegistry
)

func (m HostnameMode) String() string {
	switch m {
	case HostnameNever:
		return "never"
	case HostnameAlways:
		return "always"
	case HostnamePerRegistry:
		return "per_registry"
	}
	return "unknown"
}

// Descriptor is the data about one ecosystem.
type Descriptor struct {
	ID Ecosystem
	// Hostname is how the ecosystem's registries are addressed.
	Hostname HostnameMode
	// OSVFamilies are the OSV ecosystem names that describe this ecosystem,
	// sorted; an OSV name appears under at most one ecosystem. Empty when OSV
	// has no mapping.
	OSVFamilies []string
	// OSVIndexed is true when cached versions are matched against ingested
	// OSV data. npm has OSV families but is false: its advisories come from
	// npm's own advisory API.
	OSVIndexed bool
	// OSVOwnFeed is true when the OSV families' records are not on osv.dev
	// but published by the ecosystem itself, and ingested by a job of their
	// own: the osv.dev sync never fetches them.
	OSVOwnFeed bool
	// HostedCapable is true when a tenant can host the ecosystem.
	HostedCapable bool
}

// descriptors is the table, in the canonical order.
var descriptors = []Descriptor{
	{ID: NPM, OSVFamilies: []string{"npm"}, HostedCapable: true},
	{ID: PyPI, OSVFamilies: []string{"PyPI"}, OSVIndexed: true, HostedCapable: true},
	{ID: Maven, OSVFamilies: []string{"Maven"}, OSVIndexed: true, HostedCapable: true},
	{ID: NuGet, OSVFamilies: []string{"NuGet"}, OSVIndexed: true, HostedCapable: true},
	{ID: Go, OSVFamilies: []string{"Go"}, OSVIndexed: true, HostedCapable: true},
	{ID: Cargo, OSVFamilies: []string{"crates.io"}, OSVIndexed: true, HostedCapable: true},
	{ID: RubyGems, OSVFamilies: []string{"RubyGems"}, OSVIndexed: true, HostedCapable: true},
	{ID: Composer, OSVFamilies: []string{"Packagist"}, OSVIndexed: true, HostedCapable: true},
	{ID: Terraform, Hostname: HostnameAlways, HostedCapable: true},
	{
		ID: Apt,
		OSVFamilies: []string{
			// Debian's archive covers every release (Debian:11, Debian:12, ...);
			// its records name the source package.
			"Debian",
			// Ubuntu names the source package, one entry per release
			// ("Ubuntu:22.04:LTS"). The Ubuntu Pro pockets (esm-infra, esm-apps)
			// are releases of their own ("Ubuntu:Pro:18.04:LTS"), where a fix is
			// written "...+esm1": a package from the public archive is only ever
			// matched against its own release, so an ESM-only fix cannot make it
			// look vulnerable.
			"Ubuntu",
		},
		OSVIndexed:    true,
		HostedCapable: true,
	},
	{
		ID: RPM,
		OSVFamilies: []string{
			// RESF's Rocky Linux and AlmaLinux publish the same record shape: one
			// entry per source package and major release (Rocky Linux:9), with
			// epoch:version-release fixes.
			"AlmaLinux",
			"Rocky Linux",
			// SUSE and openSUSE name the source package, one entry per product
			// ("SUSE:Linux Enterprise Module for Basesystem 15 SP5", "openSUSE:Leap
			// 15.6"; SLE 15 service packs appear as modules and "-LTSS" products,
			// not as one Server entry), with version-release fixes that never
			// carry an epoch. Both families appear in both OSV directories.
			"SUSE",
			"openSUSE",
		},
		OSVIndexed:    true,
		HostedCapable: true,
	},
	{
		ID: Apk,
		// Alpine's records name the origin (source) package, one entry per
		// branch (Alpine:v3.20).
		OSVFamilies:   []string{"Alpine"},
		OSVIndexed:    true,
		HostedCapable: true,
	},
	{ID: Docker, Hostname: HostnameAlways, HostedCapable: true},
	{ID: Helm, Hostname: HostnamePerRegistry, HostedCapable: true},
	// Bottles are mirrored from ghcr.io only: a Homebrew tap is a git
	// repository, which kurra does not host. Homebrew publishes its own OSV
	// records (formulae.brew.sh/api/advisories.json), not on osv.dev.
	{ID: Homebrew, OSVFamilies: []string{"Homebrew"}, OSVIndexed: true, OSVOwnFeed: true},
}

// All lists every ecosystem in the canonical order: delivery capability rows
// and the control coverage table follow it. Callers must not modify it.
var All = func() []Ecosystem {
	out := make([]Ecosystem, len(descriptors))
	for i, d := range descriptors {
		out[i] = d.ID
	}
	return out
}()

// index maps an ecosystem to its position in descriptors.
var index = func() map[Ecosystem]int {
	m := make(map[Ecosystem]int, len(descriptors))
	for i, d := range descriptors {
		m[d.ID] = i
	}
	return m
}()

// Names is All as plain strings, for rendering the list and for code that
// works on wire values. Each call returns a new slice.
func Names() []string {
	out := make([]string, len(All))
	for i, e := range All {
		out[i] = string(e)
	}
	return out
}

// Parse returns the ecosystem whose wire value is s. It is the one place a
// string from outside (a query parameter, a request body, a database row)
// becomes an Ecosystem: the match is exact, so "NPM" and "oci" are unknown.
func Parse(s string) (Ecosystem, bool) {
	e := Ecosystem(s)
	if _, ok := index[e]; !ok {
		return "", false
	}
	return e, true
}

// Get returns e's descriptor. ok is false for an unknown ecosystem. The
// result is a copy the caller may modify.
func Get(e Ecosystem) (Descriptor, bool) {
	i, ok := index[e]
	if !ok {
		return Descriptor{}, false
	}
	return clone(descriptors[i]), true
}

// Descriptors returns a copy of the table in canonical order.
func Descriptors() []Descriptor {
	out := make([]Descriptor, len(descriptors))
	for i, d := range descriptors {
		out[i] = clone(d)
	}
	return out
}

// HostedCapable returns the ecosystems a tenant can host, in canonical order.
func HostedCapable() []Ecosystem {
	out := make([]Ecosystem, 0, len(descriptors))
	for _, d := range descriptors {
		if d.HostedCapable {
			out = append(out, d.ID)
		}
	}
	return out
}

func clone(d Descriptor) Descriptor {
	d.OSVFamilies = slices.Clone(d.OSVFamilies)
	return d
}
