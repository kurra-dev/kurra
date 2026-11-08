// Package controlcoverage says which security controls cover which
// ecosystems. A control that covers only some of them, without saying so,
// gives a false sense of coverage, so the console, the API and the docs all
// read this one table, and tests tie it to the code: the adapters that
// implement a control's interface, and the enterprise wiring behind it.
package controlcoverage

import (
	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// Control is a check that runs on the mirror pull path and can cover some
// ecosystems and not others.
type Control string

const (
	Reputation Control = "reputation"
	MinimumAge Control = "minimum_age"
	Advisory   Control = "advisory"
	License    Control = "license"
	// RegistrySignature is what the registry signature policy governs: a
	// signature by whoever signs for the registry (its metadata, its index, a
	// checksum database) and one by the publisher or distribution over a
	// package or its checksums. One policy judges both, so they are one control;
	// an entry's detail says which it is.
	RegistrySignature Control = "registry_signature"
	// BuildAttestation is a signed statement of how a file was built, and the
	// provenance it carries: where, from which source, by which workflow.
	// Provenance exists only inside a verified attestation, so it is covered
	// wherever an attestation is.
	BuildAttestation Control = "build_attestation"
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

// A level answers two questions: does the ecosystem offer the mechanism, and
// does kurra use it.
const (
	// Covered means the ecosystem offers it and kurra uses it.
	Covered Level = "covered"
	// Partial means kurra uses part of what the ecosystem offers; Detail says
	// which part.
	Partial Level = "partial"
	// NotCovered means kurra does not use it, and a setting for it does nothing:
	// the ecosystem has no such mechanism, or has one that kurra does not use.
	// Cause says which.
	NotCovered Level = "not_covered"
)

// Cause says whose limit it is that a control does not run, or does not run
// everywhere. It tells an ecosystem that offers nothing to check apart from
// one that offers something kurra does not check.
type Cause string

const (
	// EcosystemLacks means the ecosystem has no such mechanism, so there is
	// nothing for kurra to check or use.
	EcosystemLacks Cause = "ecosystem"
	// KurraLacks means the ecosystem has the mechanism and kurra does not use
	// it: not built yet, or left out on purpose, which Detail says.
	KurraLacks Cause = "kurra"
)

// Need is something a covered control needs before it runs, besides the
// ecosystem having the mechanism: a thing the tenant does, or a condition of the
// upstream or the build.
type Need string

const (
	// NeedsKeys means the check compares against public keys the tenant
	// registers on the registry, and judges nothing until one is.
	NeedsKeys Need = "keys"
	// NeedsPublicUpstream means the check runs only when the upstream is the
	// ecosystem's public registry, which is where it publishes the evidence.
	NeedsPublicUpstream Need = "public_upstream"
	// NeedsEnterprise means the check itself is part of the enterprise build.
	NeedsEnterprise Need = "enterprise"
)

// Name is what a document calls n.
func (n Need) Name() string {
	switch n {
	case NeedsKeys:
		return "Keys you register"
	case NeedsPublicUpstream:
		return "Public upstream"
	case NeedsEnterprise:
		return "Enterprise"
	}
	return string(n)
}

// Entry is one control's coverage of one ecosystem. Detail says how it is
// covered, or why it is not. Cause is set on every entry that is not covered,
// and on a partial one when a single cause explains the part that is not; it
// is empty on a covered entry, and on a partial one whose uncovered part has
// more than one cause, which Detail then names. Needs lists what a control that
// runs depends on.
type Entry struct {
	Level  Level
	Detail string
	Cause  Cause
	Needs  []Need
}

// with is e needing what it lists.
func (e Entry) with(needs ...Need) Entry {
	e.Needs = needs
	return e
}

func covered(detail string) Entry { return Entry{Level: Covered, Detail: detail} }

// partial is covered in part, for reasons Detail separates.
func partial(detail string) Entry { return Entry{Level: Partial, Detail: detail} }

// partialEcosystem and partialKurra are covered in part, and the part that is
// not is the ecosystem's or kurra's.
func partialEcosystem(detail string) Entry {
	return Entry{Level: Partial, Detail: detail, Cause: EcosystemLacks}
}
func partialKurra(detail string) Entry {
	return Entry{Level: Partial, Detail: detail, Cause: KurraLacks}
}

// ecosystemLacks and kurraLacks are not covered, because the ecosystem has no
// such mechanism, or because it has one and kurra does not use it.
func ecosystemLacks(reason string) Entry {
	return Entry{Level: NotCovered, Detail: reason, Cause: EcosystemLacks}
}
func kurraLacks(reason string) Entry {
	return Entry{Level: NotCovered, Detail: reason, Cause: KurraLacks}
}

const (
	distroNames    = "Package names are set by the distribution, not by whoever publishes, so there is no popular name to imitate."
	noPushTime     = "The registry protocol states no push time, and an image's created time is written by whoever built it."
	noAttestations = "The registry publishes no build attestations."
	byMirrorKeys   = ", against keys registered on the mirror."
	publicRegistry = ", for packages from the public registry."
)

// table is the coverage of every ecosystem in registries.Ecosystems.
var table = map[ecosystem.Ecosystem]map[Control]Entry{
	ecosystem.NPM: {
		DigestCheck:       covered("The dist.integrity (SHA-512, or SHA-256) in the package's metadata."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("Registry signature: the registry's signature over the package metadata. npm has no publisher signature on a tarball."),
		BuildAttestation:  covered("Sigstore build provenance" + publicRegistry).with(NeedsPublicUpstream),
	},
	ecosystem.PyPI: {
		DigestCheck:       covered("The SHA-256 of each file in the project's simple index, and of each .metadata file."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: ecosystemLacks("PyPI signs nothing. It stopped accepting publisher PGP signatures in 2023 (old .asc files are still served), and signed repository metadata (PEP 458) is not deployed. It publishes build attestations instead."),
		BuildAttestation:  covered("PEP 740 attestation" + publicRegistry).with(NeedsPublicUpstream),
	},
	ecosystem.RubyGems: {
		DigestCheck:       covered("The SHA-256 of each file in the compact index."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered("From the public registry's licenses, normalized to SPDX by deps.dev."),
		RegistrySignature: kurraLacks("Package signature: a gem can carry its author's signature (gem cert), which Kurra does not check; RubyGems' guide notes it is rarely used, as there is no chain of trust. RubyGems.org publishes no registry signature."),
		BuildAttestation:  covered("Sigstore attestation" + publicRegistry).with(NeedsPublicUpstream),
	},
	ecosystem.Cargo: {
		DigestCheck:       covered("The cksum (SHA-256) in the sparse index."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: ecosystemLacks("Cargo registries publish nothing to verify a crate against."),
		BuildAttestation:  ecosystemLacks("crates.io publishes no build attestations: its trusted publishing design leaves provenance verification out of scope."),
	},
	ecosystem.Composer: {
		DigestCheck:       ecosystemLacks("The dist.shasum in Packagist's metadata is empty for its GitHub archives, so there is nothing to hold a file to."),
		Reputation:        covered(""),
		MinimumAge:        covered("The later of the commit time in the package's metadata and Packagist's published-time. The commit time is the publisher's to choose, so a version is also held for the age after this registry first saw it. A dist the repository gives no reference for is outside the check."),
		Advisory:          covered(""),
		License:           covered("From Packagist's package document, where the license is an SPDX identifier."),
		RegistrySignature: ecosystemLacks("Packagist publishes nothing to verify a package against."),
		BuildAttestation:  ecosystemLacks(noAttestations),
	},
	ecosystem.Go: {
		DigestCheck:       partial("The upstream publishes no digest per file. A module's zip and go.mod are held to the hash the Go checksum database records for them, and a mismatch is refused before the file is stored, whatever the tenant's policies. A module the database has no hash for, a mirror of a private upstream (not asked, so as not to send module names to a third party) and the .info file are not held."),
		Reputation:        covered(""),
		MinimumAge:        covered("The commit time in the module's .info. A publisher can backdate it, so a version is also held for the age after this registry first saw it; a version cached before the policy was enabled counts from when it was cached."),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("Registry signature: the Go checksum database, a signed transparency log of module hashes. Go modules have no publisher signature."),
		BuildAttestation:  ecosystemLacks(noAttestations),
	},
	ecosystem.Maven: {
		DigestCheck:       partial("A released file is held to the .sha256 beside it. A file with none (older releases on Maven Central) is not held: a .sha1 or .md5 is not used for a decision, and a .sha512 alone is not asked for."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("Package signature: the OpenPGP signature beside each file" + byMirrorKeys + " Maven Central does not sign its metadata.").with(NeedsKeys),
		BuildAttestation:  covered("The Sigstore bundle (.sigstore.json) beside a file, where the publisher deployed one; Maven Central serves them, optionally, since January 2025. A file with no bundle is recorded as unsigned."),
	},
	ecosystem.NuGet: {
		DigestCheck:       covered("The SHA-512 packageHash in the catalog entry a registration leaf links to. A feed with no catalog entry states none, and the file is fetched without one."),
		Reputation:        covered(""),
		MinimumAge:        covered(""),
		Advisory:          covered(""),
		License:           covered(""),
		RegistrySignature: covered("Registry signature: the repository signature on each package. A package can also carry its author's signature: it must hold, but no author certificate is trusted, so only the repository vouches."),
		BuildAttestation:  ecosystemLacks("NuGet's protocol carries no build attestation with a package."),
	},
	ecosystem.Apt: {
		DigestCheck:       covered("A by-hash path carries its hash. A .deb is held to the SHA-256 in the Packages index that the Release file lists, for a suite the mirror has served a Release for."),
		Reputation:        ecosystemLacks(distroNames),
		MinimumAge:        covered("The Last-Modified of the package file in the repository. A new security update is refused like any other new version."),
		Advisory:          covered(""),
		License:           ecosystemLacks("A Debian control file has no license field; the license is free text in the package's copyright file."),
		RegistrySignature: covered("Registry signature: the signed Release file and the package indexes it lists" + byMirrorKeys + " A .deb carries no signature that apt's repository protocol checks; debsig exists outside it, and archives do not use it.").with(NeedsKeys),
		BuildAttestation:  ecosystemLacks(noAttestations),
	},
	ecosystem.Apk: {
		DigestCheck:       kurraLacks("APKINDEX lists a SHA-1 of each package's control segment, which Kurra does not use to hold the file. The package signature is checked after the fetch under the registry signature policy."),
		Reputation:        ecosystemLacks(distroNames),
		MinimumAge:        covered("The build time in the repository's APKINDEX, which lists only each package's current version. The builder writes it, so a package is also held for the age after this registry first saw it. A new security update is refused like any other new version."),
		Advisory:          covered(""),
		License:           covered("The license in the package's .PKGINFO, judged when the file is first read and remembered for the tenant."),
		RegistrySignature: covered("Registry and package signature: the signature on each package, and on the APKINDEX that lists it" + byMirrorKeys).with(NeedsKeys),
		BuildAttestation:  ecosystemLacks(noAttestations),
	},
	ecosystem.RPM: {
		DigestCheck:       covered("A checksum-named repodata file carries its hash. An .rpm is held to the SHA-256 or SHA-512 in primary.xml, which repomd.xml lists."),
		Reputation:        ecosystemLacks(distroNames),
		MinimumAge:        covered("The file time in the repository's primary metadata. A new security update is refused like any other new version."),
		Advisory:          covered(""),
		License:           covered("The license in the package's header, judged when the file is first read and remembered for the tenant. Only an SPDX expression is read: older RPMs state free text such as \"GPLv2+\", which is unknown and follows the policy's unknown_action (refused by default)."),
		RegistrySignature: covered("Registry and package signature: the signature on each package, and on the repomd.xml that lists it" + byMirrorKeys).with(NeedsKeys),
		BuildAttestation:  ecosystemLacks(noAttestations),
	},
	ecosystem.Docker: {
		DigestCheck:       partial("A manifest or blob requested by digest is held to it. A tag names no digest, so what it resolves to is not held."),
		Reputation:        covered(""),
		MinimumAge:        ecosystemLacks(noPushTime),
		Advisory:          partialKurra("Checked after the image is cached, from its SBOM: each package is matched against the advisories of its distribution or language, and in block mode a later pull of an image with a fixable advisory at or above the block severity is refused. The first pull is never checked. Packages from Red Hat and UBI, Amazon Linux, Photon OS and SUSE Linux Enterprise, and programs found by their files rather than a package manager (a Node.js or Python build), are listed as not evaluated."),
		License:           ecosystemLacks("An image has no per-artifact license source."),
		RegistrySignature: covered("The registry protocol has no registry signature of its own. An image signed with a cosign key is checked against the keys registered on the mirror, whether the signature is a signature image or a bundle attached as an OCI referrer; a signature does not name its key, so an image signed by a key the mirror does not hold is unverifiable. A Notation signature attached as an OCI referrer is trusted when its certificate chain contains a certificate registered on the mirror, and is held to the image, its expiry and the validity of its certificates; revocation of the signing certificate and timestamp countersignatures are not checked. Keyless cosign signatures are judged under the build attestation policy.").with(NeedsKeys),
		BuildAttestation:  covered("Keyless cosign signature, whether a signature image or a bundle attached as an OCI referrer. BuildKit's in-toto attestations are not checked."),
	},
	ecosystem.Helm: {
		DigestCheck:       partial("Classic repositories: the digest in index.yaml; a chart without one is cached and flagged. OCI charts: held by digest, not by tag."),
		Reputation:        covered(""),
		MinimumAge:        partialEcosystem("Classic chart repositories, by the created time in their index, which whoever runs the index tool writes, so a chart is also held for the age after this registry first saw it. OCI charts are images and have no publish time."),
		Advisory:          kurraLacks("Not covered yet. A chart lists no installed packages: its risk is the images it deploys, which Kurra does not find or evaluate. An OCI chart's SBOM is generated but not matched against advisories."),
		License:           ecosystemLacks("A chart has no per-artifact license source."),
		RegistrySignature: covered("Package signature: the provenance (.prov) file of a chart, against keys registered on the mirror, whether it sits beside a classic repository's chart or is the provenance layer `helm push` uploads with an OCI chart. A chart with none is recorded as unsigned. A classic index.yaml is not signed. An OCI chart's keyless cosign signature is judged under the build attestation policy.").with(NeedsKeys),
		BuildAttestation:  partialEcosystem("OCI charts only (keyless cosign signature). Classic chart repositories publish no attestation."),
	},
	ecosystem.Terraform: {
		DigestCheck:       ecosystemLacks("A provider archive is compared with its signed SHA256SUMS after the fetch, under the registry signature policy. A module publishes no digest."),
		Reputation:        covered(""),
		MinimumAge:        covered("The public Terraform Registry's publish time. A registry that states none gives an unknown age."),
		Advisory:          ecosystemLacks("OSV has no Terraform ecosystem, so there is no advisory data keyed by provider or module. A provider is a Go binary whose dependencies could be listed and matched; that is not built."),
		License:           ecosystemLacks("A provider or module has no per-artifact license source."),
		RegistrySignature: covered("Package signature: provider archives, against their signed SHA256SUMS. The checksums are signed by the key HashiCorp's registry pins for its own namespace, and by the key the upstream's response embeds for any other. Modules publish nothing to check, and the registry's response is not itself signed."),
		BuildAttestation:  ecosystemLacks(noAttestations),
	},
	ecosystem.Homebrew: {
		DigestCheck:       covered("The SHA-256 each bottle is named by, and the digest ghcr.io gives each bottle index."),
		Reputation:        ecosystemLacks("Only homebrew/core formulae are served, and Homebrew reviews each before it is merged, so a name close to a popular one is a real formula, not an imitation."),
		MinimumAge:        kurraLacks("Not used. Homebrew's metadata points every up-to-date client at the latest version only, so holding a new version back would leave nothing to install."),
		Advisory:          covered("Homebrew's own advisory feed, matched against the bottle's formula and version; findings against a formula's bundled resources included."),
		License:           covered("The SPDX expression the formula's signed metadata or bottle index names. A formula that names none has an unknown license, which follows the policy's unknown_action (refused by default)."),
		RegistrySignature: ecosystemLacks("homebrew/core publishes no registry signature."),
		BuildAttestation:  kurraLacks("Not checked by kurra. Each bottle has a GitHub build attestation, which brew verifies itself with HOMEBREW_VERIFY_ATTESTATIONS=1, including for bottles served through kurra."),
	},
}

// homebrewNotBuilt is the coverage of a homebrew control kurra has but does
// not apply to bottles yet.
// HostedControls lists the controls a hosted registry has, in the order tables
// show them. The others run on the mirror pull path and have nothing to judge
// in a registry kurra is the origin of. A hosted registry decides these when a
// file is published, against the keys registered on that registry; the tenant's
// signature and attestation policies govern mirrors only. What a hosted
// registry would sign itself, such as a registry's metadata, is not a check at
// publish and is not in this table: kurra holds no signing keys.
var HostedControls = []Control{RegistrySignature, BuildAttestation}

// hostedTable is what each ecosystem's hosted registry checks when a file is
// published and keeps for the package page. It lists every ecosystem in
// registries.Ecosystems.
var hostedTable = map[ecosystem.Ecosystem]map[Control]Entry{
	ecosystem.NPM: {
		RegistrySignature: ecosystemLacks("An npm publish carries no publisher signature to check."),
		BuildAttestation:  partial("The Sigstore provenance bundle of `npm publish --provenance` is verified against the published tarball under the registry's attestations setting (ignore, accept or require-valid), when the build can verify it. A bundle that fails or cannot be read is recorded as failed. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature.").with(NeedsEnterprise),
	},
	ecosystem.PyPI: {
		RegistrySignature: ecosystemLacks("PyPI has no publisher signature: it removed PGP signatures in 2023. An upload's attestations are judged under build attestation."),
		BuildAttestation:  partial("The PEP 740 attestations an upload carries are verified against the uploaded file under the registry's attestations setting (ignore, accept or require-valid), when the build can verify them. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature.").with(NeedsEnterprise),
	},
	ecosystem.RubyGems: {
		RegistrySignature: kurraLacks("A gem can carry its author's signature (gem cert), which a hosted registry does not check."),
		BuildAttestation:  kurraLacks("`gem push --attestation` sends Sigstore bundles with a gem; a hosted registry does not verify them."),
	},
	ecosystem.Cargo: {
		RegistrySignature: ecosystemLacks("A crate is published without a signature."),
		BuildAttestation:  ecosystemLacks("A crate is published without an attestation."),
	},
	ecosystem.Composer: {
		RegistrySignature: ecosystemLacks("A Composer package carries no signature."),
		BuildAttestation:  ecosystemLacks("A Composer package carries no build attestation."),
	},
	ecosystem.Go: {
		RegistrySignature: ecosystemLacks("A Go module carries no publisher signature."),
		BuildAttestation:  ecosystemLacks("A Go module carries no build attestation."),
	},
	ecosystem.Maven: {
		RegistrySignature: covered("Package signature: the OpenPGP signature (.asc) beside each file, against keys registered on the registry, when the second of the pair is deployed and again when the version is committed. The registry's signature_policy (verify or require) decides whether a version without a verified signature can become available. With no key registered a signature is stored unverified.").with(NeedsKeys),
		BuildAttestation:  partial("The Sigstore bundle (.sigstore.json) deployed beside a file is verified against that file under the registry's attestations setting (ignore, accept or require-valid), when the build can verify it. Under require-valid every file of a version needs a bundle that verifies before the version can become available. A bundle that fails or cannot be read is recorded as failed. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature.").with(NeedsEnterprise),
	},
	ecosystem.NuGet: {
		RegistrySignature: kurraLacks("A .nupkg can carry its author's signature, which a hosted registry does not check."),
		BuildAttestation:  ecosystemLacks("A NuGet push carries no build attestation."),
	},
	ecosystem.Apt: {
		RegistrySignature: partialEcosystem("Registry signature: the signed Release file (InRelease and Release.gpg) a snapshot is activated with, against keys registered on the registry. A package is covered through the index that lists it, so no result is shown per package: apt's repository protocol has no per-package signature.").with(NeedsKeys),
		BuildAttestation:  ecosystemLacks("A Debian package carries no build attestation."),
	},
	ecosystem.Apk: {
		RegistrySignature: covered("Registry and package signature: the signature on each package, against the RSA keys registered on the registry (once any is registered a package must carry a signature one of them verifies; registering the first key says so), and the signature on the index.").with(NeedsKeys),
		BuildAttestation:  ecosystemLacks("An apk package carries no build attestation."),
	},
	ecosystem.RPM: {
		RegistrySignature: covered("Registry and package signature: the signature on each package, against keys registered on the registry (an unsigned package is accepted and shown as unsigned), and the repomd signature a snapshot is activated with.").with(NeedsKeys),
		BuildAttestation:  ecosystemLacks("An rpm package carries no build attestation."),
	},
	ecosystem.Docker: {
		RegistrySignature: kurraLacks("Cosign and Notation signatures are not checked when an image is pushed: a signature is a separate manifest pushed after the image, and which identity to trust is left to whoever pulls it."),
		BuildAttestation:  kurraLacks("BuildKit's in-toto attestations and cosign attestations are pushed as manifests with the image and are not judged, for the same reason."),
	},
	ecosystem.Helm: {
		RegistrySignature: partialKurra("Package signature: a chart's provenance (.prov) file, against the OpenPGP keys registered on the registry and the chart's own digest, when the chart is published. The registry's signature_policy (verify or require) decides whether a chart whose file does not verify, or that has none, is refused. The cosign signature of an OCI chart is not checked: that is left to whoever pulls it.").with(NeedsKeys),
		BuildAttestation:  kurraLacks("A chart in an OCI registry can carry a cosign signature, which a push does not judge: that is left to whoever pulls it. A classic chart repository carries no attestation."),
	},
	ecosystem.Terraform: {
		RegistrySignature: partialEcosystem("Package signature: provider archives, against the signed SHA256SUMS and a key registered on the registry: an upload without a valid signature is refused. Modules publish nothing to check.").with(NeedsKeys),
		BuildAttestation:  ecosystemLacks("A provider or module carries no build attestation."),
	},
}

// ForHosted returns c's coverage of ecosystem's hosted registries. A control
// or ecosystem the table does not list is not covered.
func ForHosted(eco ecosystem.Ecosystem, c Control) Entry {
	if e, ok := hostedTable[eco][c]; ok {
		return e
	}
	return Entry{Level: NotCovered, Detail: "This control does not run on a hosted registry."}
}

// For returns c's coverage of ecosystem. An ecosystem the table does not
// list is not covered.
func For(eco ecosystem.Ecosystem, c Control) Entry {
	if e, ok := table[eco][c]; ok {
		return e
	}
	return Entry{Level: NotCovered, Detail: "This ecosystem is not known."}
}

// Applies reports whether c does anything for ecosystem, wholly or in part.
func Applies(eco ecosystem.Ecosystem, c Control) bool { return For(eco, c).Level != NotCovered }

// CoveredBy lists the ecosystems c covers wholly or in part, in the order of
// ecosystem.All.
func CoveredBy(c Control) []ecosystem.Ecosystem {
	var out []ecosystem.Ecosystem
	for _, eco := range ecosystem.All {
		if Applies(eco, c) {
			out = append(out, eco)
		}
	}
	return out
}

// Known reports whether ecosystem is one the table lists.
func Known(name string) bool {
	_, ok := ecosystem.Parse(name)
	return ok
}
