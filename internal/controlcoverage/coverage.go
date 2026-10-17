// Package controlcoverage says which security controls cover which
// ecosystems. A control that covers only some of them, without saying so,
// gives a false sense of coverage, so the console, the API and the docs all
// read this one table, and tests tie it to the code: the adapters that
// implement a control's interface, and the enterprise wiring behind it.
package controlcoverage

import (
	"slices"

	"github.com/kurra-dev/kurra/internal/registries"
)

// Control is a check that runs on the mirror pull path and can cover some
// ecosystems and not others.
type Control string

const (
	Reputation        Control = "reputation"
	MinimumAge        Control = "minimum_age"
	Advisory          Control = "advisory"
	License           Control = "license"
	RegistrySignature Control = "registry_signature"
	BuildAttestation  Control = "build_attestation"
	// DigestCheck holds a fetched file to a digest its upstream publishes,
	// before it is stored, whatever the tenant's policies. A file judged
	// after the fetch by a signature or the checksum database is covered by
	// the signature control instead.
	DigestCheck Control = "digest"
)

// Controls lists every control, in the order tables show them.
var Controls = []Control{Reputation, MinimumAge, Advisory, License, RegistrySignature, BuildAttestation, DigestCheck}

// Name is what a screen or a document calls c.
func (c Control) Name() string {
	switch c {
	case Reputation:
		return "Name reputation"
	case MinimumAge:
		return "Minimum release age"
	case Advisory:
		return "Advisory blocking"
	case License:
		return "License policy"
	case RegistrySignature:
		return "Registry signature"
	case BuildAttestation:
		return "Build attestation"
	case DigestCheck:
		return "Digest check"
	}
	return string(c)
}

// Level is how far a control covers an ecosystem.
type Level string

const (
	// Covered means the control runs for the ecosystem.
	Covered Level = "covered"
	// Partial means it runs for part of the ecosystem; Detail says which part.
	Partial Level = "partial"
	// NotCovered means it does not run, and a setting for it does nothing.
	NotCovered Level = "not_covered"
)

// Entry is one control's coverage of one ecosystem. Detail says how it is
// covered, or why it is not.
type Entry struct {
	Level  Level
	Detail string
}

func covered(detail string) Entry    { return Entry{Covered, detail} }
func partial(detail string) Entry    { return Entry{Partial, detail} }
func notCovered(reason string) Entry { return Entry{NotCovered, reason} }

const (
	distroNames    = "Package names are set by the distribution, not by whoever publishes, so there is no popular name to imitate."
	noPushTime     = "The registry protocol states no push time, and an image's created time is written by whoever built it."
	noAttestations = "The registry publishes no build attestations."
	// noImageAdvisories is the known gap behind the Docker and Helm advisory
	// entries. The SBOM is generated; matching it is not yet done.
	noImageAdvisories = "Not covered yet: kurra generates an SBOM of each image but does not match its packages against advisories, so an image is never reported as clean. That match would run in the background, after the image is cached."
	cosignIsAttested  = "Cosign signatures are checked under the build attestation policy."
	// cosignIsAttestedLower continues a sentence.
	cosignIsAttestedLower = "cosign signatures are checked under the build attestation policy."
	byMirrorKeys          = ", against keys registered on the mirror."
	publicRegistry        = ", for packages from the public registry."
)

// table is the coverage of every ecosystem in registries.Ecosystems.
var table = map[string]map[Control]Entry{
	registries.NPM: {
		DigestCheck:       covered("The dist.integrity (SHA-512, or SHA-256) in the package's metadata."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("The registry's signature over the package metadata."),
		BuildAttestation:  covered("Sigstore build provenance" + publicRegistry),
	},
	registries.PyPI: {
		DigestCheck:       covered("The SHA-256 of each file in the project's simple index, and of each .metadata file."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: notCovered("PyPI publishes build attestations, not signatures."),
		BuildAttestation:  covered("PEP 740 attestation" + publicRegistry),
	},
	registries.RubyGems: {
		DigestCheck:       covered("The SHA-256 of each file in the compact index."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered("From the public registry's licenses, normalized to SPDX by deps.dev."),
		RegistrySignature: notCovered("RubyGems publishes build attestations, not signatures."),
		BuildAttestation:  covered("Sigstore attestation" + publicRegistry),
	},
	registries.Cargo: {
		DigestCheck:       covered("The cksum (SHA-256) in the sparse index."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: notCovered("Cargo registries publish nothing to verify a crate against."),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.Composer: {
		DigestCheck:       notCovered("The dist.shasum in Packagist's metadata is empty for its GitHub archives, so there is nothing to hold a file to."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered("From Packagist's package document, where the license is an SPDX identifier."),
		RegistrySignature: notCovered("Packagist publishes nothing to verify a package against."),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.Go: {
		DigestCheck:       notCovered("No digest per file: the checksum database signs a hash of the whole module, which is checked after the fetch under the registry signature policy."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("The Go checksum database."),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.Maven: {
		DigestCheck:       partial("A released file is held to the .sha256 beside it. A file with none (older releases on Maven Central) is not held: a .sha1 or .md5 is not used for a decision, and a .sha512 alone is not asked for."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("The OpenPGP signature beside each file" + byMirrorKeys),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.NuGet: {
		DigestCheck:       covered("The SHA-512 packageHash in the catalog entry a registration leaf links to. A feed with no catalog entry states none, and the file is fetched without one."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("The repository signature on each package."),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.Apt: {
		DigestCheck:       covered("A by-hash path carries its hash. A .deb is held to the SHA-256 in the Packages index that the Release file lists, for a suite the mirror has served a Release for."),
		Reputation:        notCovered(distroNames),
		MinimumAge:        covered("The Last-Modified of the package file in the repository. A new security update is refused like any other new version."),
		Advisory:          covered(""),
		License:           notCovered("A Debian control file has no license field; the license is free text in the package's copyright file."),
		RegistrySignature: covered("The signed Release file and the package indexes it lists" + byMirrorKeys),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.Apk: {
		DigestCheck:       notCovered("APKINDEX lists a SHA-1 of each package's control segment, which is not used to hold the file. The package signature is checked after the fetch under the registry signature policy."),
		Reputation:        notCovered(distroNames),
		MinimumAge:        covered("The build time in the repository's APKINDEX, which lists only each package's current version. A new security update is refused like any other new version."),
		Advisory:          covered(""),
		License:           covered("The license in the package's .PKGINFO, judged when the file is first read and remembered for the tenant."),
		RegistrySignature: covered("The signature on each package, and on the APKINDEX that lists it" + byMirrorKeys),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.RPM: {
		DigestCheck:       covered("A checksum-named repodata file carries its hash. An .rpm is held to the SHA-256 or SHA-512 in primary.xml, which repomd.xml lists."),
		Reputation:        notCovered(distroNames),
		MinimumAge:        covered("The file time in the repository's primary metadata. A new security update is refused like any other new version."),
		Advisory:          covered(""),
		License:           covered("The license in the package's header, judged when the file is first read and remembered for the tenant. Only an SPDX expression is read: older RPMs state free text such as \"GPLv2+\", which is not evaluated."),
		RegistrySignature: covered("The signature on each package, and on the repomd.xml that lists it" + byMirrorKeys),
		BuildAttestation:  notCovered(noAttestations),
	},
	registries.Docker: {
		DigestCheck:       partial("A manifest or blob requested by digest is held to it. A tag names no digest, so what it resolves to is not held."),
		Reputation:        covered(""),
		MinimumAge:        notCovered(noPushTime),
		Advisory:          notCovered(noImageAdvisories),
		License:           notCovered("An image has no per-artifact license source."),
		RegistrySignature: notCovered(cosignIsAttested),
		BuildAttestation:  covered("Cosign signature."),
	},
	registries.Helm: {
		DigestCheck:       partial("Classic repositories: the digest in index.yaml; a chart without one is cached and flagged. OCI charts: held by digest, not by tag."),
		Reputation:        covered(""),
		MinimumAge:        partial("Classic chart repositories, by the created time in their index. OCI charts are images and have no publish time."),
		Advisory:          notCovered("Not covered yet. A chart lists no installed packages: its risk is the images it deploys, which kurra does not find or evaluate. An OCI chart's SBOM is generated but not matched against advisories."),
		License:           notCovered("A chart has no per-artifact license source."),
		RegistrySignature: partial("Classic repositories: the provenance (.prov) file, against keys registered on the mirror. OCI charts: " + cosignIsAttestedLower),
		BuildAttestation:  partial("OCI charts only (cosign signature). Classic chart repositories publish no attestation."),
	},
	registries.Terraform: {
		DigestCheck:       notCovered("A provider archive is compared with its signed SHA256SUMS after the fetch, under the registry signature policy. A module publishes no digest."),
		Reputation:        covered(""),
		MinimumAge:        covered("The public Terraform Registry's publish time. A registry that states none gives an unknown age."),
		Advisory:          notCovered("OSV has no Terraform ecosystem, so there is no advisory data keyed by provider or module. A provider is a Go binary whose dependencies could be listed and matched; that is not built."),
		License:           notCovered("A provider or module has no per-artifact license source."),
		RegistrySignature: covered("Provider archives, against their signed SHA256SUMS. Modules publish nothing to check."),
		BuildAttestation:  notCovered(noAttestations),
	},
}

// HostedControls lists the controls a hosted registry has, in the order tables
// show them. The others run on the mirror pull path and have nothing to judge
// in a registry kurra is the origin of. A hosted registry decides these when a
// file is published, against the keys registered on that registry; the tenant's
// signature and attestation policies govern mirrors only.
var HostedControls = []Control{RegistrySignature, BuildAttestation}

const (
	noHostedSignature   = "Nothing is checked when a package is published."
	noHostedAttestation = "No build attestation is checked when a package is published."
)

// hostedTable is what each ecosystem's hosted registry checks when a file is
// published and keeps for the package page. It lists every ecosystem in
// registries.Ecosystems.
var hostedTable = map[string]map[Control]Entry{
	registries.NPM: {
		RegistrySignature: notCovered(noHostedSignature),
		BuildAttestation:  partial("The Sigstore provenance bundle of `npm publish --provenance` is verified against the published tarball under the registry's attestations setting (ignore, accept or require-valid), when the build can verify it. A bundle that fails or cannot be read is recorded as failed. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature."),
	},
	registries.PyPI: {
		RegistrySignature: notCovered("PyPI publishes build attestations, not signatures."),
		BuildAttestation:  partial("The PEP 740 attestations an upload carries are verified against the uploaded file under the registry's attestations setting (ignore, accept or require-valid), when the build can verify them. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature."),
	},
	registries.RubyGems: {
		RegistrySignature: notCovered(noHostedSignature),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Cargo: {
		RegistrySignature: notCovered(noHostedSignature),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Composer: {
		RegistrySignature: notCovered(noHostedSignature),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Go: {
		RegistrySignature: notCovered(noHostedSignature),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Maven: {
		RegistrySignature: covered("The OpenPGP signature (.asc) beside each file, against keys registered on the registry, when the second of the pair is deployed and again when the version is committed. The registry's signature_policy (verify or require) decides whether a version without a verified signature can become available."),
		BuildAttestation:  partial("The Sigstore bundle (.sigstore.json) deployed beside a file is verified against that file under the registry's attestations setting (ignore, accept or require-valid), when the build can verify it. Under require-valid every file of a version needs a bundle that verifies before the version can become available. A bundle that fails or cannot be read is recorded as failed. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature."),
	},
	registries.NuGet: {
		RegistrySignature: notCovered(noHostedSignature),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Apt: {
		RegistrySignature: partial("The signed Release file (InRelease and Release.gpg) a snapshot is activated with, against keys registered on the registry. A package is covered through the index that lists it, so no result is shown per package."),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Apk: {
		RegistrySignature: covered("The signature on each package, against the RSA keys registered on the registry (once any is registered a package must carry a signature one of them verifies), and the signature on the index."),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.RPM: {
		RegistrySignature: covered("The signature on each package, against keys registered on the registry (an unsigned package is accepted and shown as unsigned), and the repomd signature a snapshot is activated with."),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Docker: {
		RegistrySignature: notCovered("Cosign signatures are not checked when an image is pushed: a signature is a separate manifest pushed after the image, and which identity to trust is left to whoever pulls it."),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Helm: {
		RegistrySignature: partial("A chart's provenance (.prov) file, against the OpenPGP keys registered on the registry and the chart's own digest, when the chart is published. The registry's signature_policy (verify or require) decides whether a chart whose file does not verify, or that has none, is refused. The cosign signature of an OCI chart is not checked: that is left to whoever pulls it."),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
	registries.Terraform: {
		RegistrySignature: partial("Provider archives, against the signed SHA256SUMS and a key registered on the registry: an upload without a valid signature is refused. Modules publish nothing to check."),
		BuildAttestation:  notCovered(noHostedAttestation),
	},
}

// ForHosted returns c's coverage of ecosystem's hosted registries. A control
// or ecosystem the table does not list is not covered.
func ForHosted(ecosystem string, c Control) Entry {
	if e, ok := hostedTable[ecosystem][c]; ok {
		return e
	}
	return notCovered("This control does not run on a hosted registry.")
}

// For returns c's coverage of ecosystem. An ecosystem the table does not
// list is not covered.
func For(ecosystem string, c Control) Entry {
	if e, ok := table[ecosystem][c]; ok {
		return e
	}
	return notCovered("This ecosystem is not known.")
}

// Applies reports whether c does anything for ecosystem, wholly or in part.
func Applies(ecosystem string, c Control) bool { return For(ecosystem, c).Level != NotCovered }

// CoveredBy lists the ecosystems c covers wholly or in part, in the order of
// registries.Ecosystems.
func CoveredBy(c Control) []string {
	var out []string
	for _, name := range registries.Ecosystems {
		if Applies(name, c) {
			out = append(out, name)
		}
	}
	return out
}

// Known reports whether ecosystem is one the table lists.
func Known(ecosystem string) bool { return slices.Contains(registries.Ecosystems, ecosystem) }
