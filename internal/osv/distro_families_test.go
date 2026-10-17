package osv

import "testing"

func ecosystemRange(events ...Event) []Range { return []Range{{Type: "ECOSYSTEM", Events: events}} }

// UBUNTU-CVE-2023-39351: freerdp2 is fixed in the public archive for focal and
// jammy, and for bionic only as 2.2.0+dfsg1-0ubuntu0.18.04.4+esm1 in the
// esm-infra pocket, which is a release of its own (Ubuntu:Pro:18.04:LTS).
func TestAffectsIn_UbuntuESMFixIsForTheProReleaseOnly(t *testing.T) {
	bionicPro := Affected{
		Package: Package{Ecosystem: "Ubuntu:Pro:18.04:LTS", Name: "freerdp2"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: "2.2.0+dfsg1-0ubuntu0.18.04.4+esm1"}),
	}
	focal := Affected{
		Package: Package{Ecosystem: "Ubuntu:20.04:LTS", Name: "freerdp2"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: "2.2.0+dfsg1-0ubuntu0.20.04.5"}),
	}
	jammy := Affected{
		Package: Package{Ecosystem: "Ubuntu:22.04:LTS", Name: "freerdp2"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: "2.6.1+dfsg1-3ubuntu2.4"}),
	}

	// The newest freerdp2 in the public bionic archive sorts below the ESM fix.
	// A bionic mirror must not be judged by the Pro entry, which it can never
	// reach: that is the only entry bionic has, so it has no advisory.
	const bionicArchive = "2.2.0+dfsg1-0ubuntu0.18.04.4"
	for _, aff := range []Affected{bionicPro, focal, jammy} {
		got, ok := AffectsIn("apt", "Ubuntu:18.04:LTS", bionicArchive, aff)
		if got || !ok {
			t.Errorf("%s entry for a bionic archive package: got (%v, %v), want a confident not-affected", aff.Package.Ecosystem, got, ok)
		}
	}

	// A mirror of the Pro pocket is judged by it: the archive version is
	// vulnerable, the +esm1 build is the fix.
	if got, ok := AffectsIn("apt", "Ubuntu:Pro:18.04:LTS", bionicArchive, bionicPro); !got || !ok {
		t.Errorf("archive version against the Pro entry: got (%v, %v), want affected", got, ok)
	}
	if got, ok := AffectsIn("apt", "Ubuntu:Pro:18.04:LTS", "2.2.0+dfsg1-0ubuntu0.18.04.4+esm1", bionicPro); got || !ok {
		t.Errorf("esm1 build against the Pro entry: got (%v, %v), want not affected", got, ok)
	}

	// Each public release is judged by its own row: the jammy fix sorts above
	// every focal version, so a focal package is not read against it.
	if got, ok := AffectsIn("apt", "Ubuntu:20.04:LTS", "2.2.0+dfsg1-0ubuntu0.20.04.5", focal); got || !ok {
		t.Errorf("focal fix: got (%v, %v), want not affected", got, ok)
	}
	if got, ok := AffectsIn("apt", "Ubuntu:20.04:LTS", "2.2.0+dfsg1-0ubuntu0.20.04.4", focal); !got || !ok {
		t.Errorf("focal before the fix: got (%v, %v), want affected", got, ok)
	}
	if got, ok := AffectsIn("apt", "Ubuntu:20.04:LTS", "2.2.0+dfsg1-0ubuntu0.20.04.5", jammy); got || !ok {
		t.Errorf("jammy entry for a focal package: got (%v, %v), want a confident not-affected", got, ok)
	}
}

// SUSE-SU-2024:0030-1: libcryptopp, one entry per product, fixed at the same
// version-release for SLE 15 SP5's Basesystem module and openSUSE Leap 15.4
// and 15.5.
func TestAffectsIn_SUSEProductEntries(t *testing.T) {
	fix := "8.6.0-150400.3.3.1"
	basesystem := Affected{
		Package: Package{Ecosystem: "SUSE:Linux Enterprise Module for Basesystem 15 SP5", Name: "libcryptopp"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: fix}),
	}
	leap155 := Affected{
		Package: Package{Ecosystem: "openSUSE:Leap 15.5", Name: "libcryptopp"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: fix}),
	}

	for _, tc := range []struct {
		name, release, version string
		aff                    Affected
		want                   bool
	}{
		{"leap before the fix", "openSUSE:Leap 15.5", "8.6.0-150400.3.2.1", leap155, true},
		{"leap at the fix", "openSUSE:Leap 15.5", fix, leap155, false},
		{"leap after the fix", "openSUSE:Leap 15.5", "8.6.0-150500.1.1", leap155, false},
		{"leap package against a SLE product", "openSUSE:Leap 15.5", "8.6.0-150400.3.2.1", basesystem, false},
		{"SLE module before the fix", "SUSE:Linux Enterprise Module for Basesystem 15 SP5", "8.6.0-150400.3.2.1", basesystem, true},
		{"SLE module against a Leap entry", "SUSE:Linux Enterprise Module for Basesystem 15 SP5", "8.6.0-150400.3.2.1", leap155, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := AffectsIn("rpm", tc.release, tc.version, tc.aff)
			if got != tc.want || !ok {
				t.Errorf("AffectsIn(%q, %q) = (%v, %v), want (%v, true)", tc.release, tc.version, got, ok, tc.want)
			}
		})
	}
}

// RHSA-2025:4487, RHSA-2025:4488 and RHSA-2025:23063 fix ruby in the RHEL 9
// AppStream for the non-modular package, the ruby:3.1 stream and the ruby:3.3
// stream. Nothing in an entry says which stream its fix belongs to, so a
// package already patched in its own stream compares older than another
// stream's fix. This is why Red Hat stays unmapped.
func TestRedHatStreamsCannotBeTold(t *testing.T) {
	const release = "Red Hat:enterprise_linux:9::appstream"
	ruby33 := Affected{
		Package: Package{Ecosystem: release, Name: "ruby"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: "0:3.3.10-5.module+el9.7.0+23651+15dc1615"}),
	}
	// Fixed in its own stream by RHSA-2025:4488, yet read as vulnerable.
	const patched31 = "0:3.1.7-146.module+el9.5.0+23003+a4c328ce"
	if got, ok := AffectsIn("rpm", release, patched31, ruby33); !got || !ok {
		t.Fatalf("got (%v, %v); the comparator alone cannot tell the streams apart, so the family stays unmapped", got, ok)
	}
	if _, _, kurra := NormalizeEcosystem(release); kurra != "" {
		t.Errorf("Red Hat resolves to %q; it must stay unmapped", kurra)
	}
}

// A fix that is not a version at all is undecided, never a confident
// not-affected.
func TestAffectsIn_UnparsableVersionIsUndecided(t *testing.T) {
	module := Affected{
		Package: Package{Ecosystem: "Rocky Linux:8", Name: "mysql"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: "mysql:8.0-8100020250212154709.489197e6"}),
	}
	if got, ok := AffectsIn("rpm", "Rocky Linux:8", "0:8.0.41-1.module+el8.10.0+23001+a1b2c3d4", module); got || ok {
		t.Errorf("module-stream fix: got (%v, %v), want undecided", got, ok)
	}
	broken := Affected{
		Package: Package{Ecosystem: "Ubuntu:22.04:LTS", Name: "x"},
		Ranges:  ecosystemRange(Event{Introduced: "0"}, Event{Fixed: "x:1.0"}),
	}
	if got, ok := AffectsIn("apt", "Ubuntu:22.04:LTS", "1.0-1", broken); got || ok {
		t.Errorf("malformed fix: got (%v, %v), want undecided", got, ok)
	}
	if got, ok := AffectsIn("apt", "Ubuntu:22.04:LTS", "not a version:", broken); got || ok {
		t.Errorf("malformed package version: got (%v, %v), want undecided", got, ok)
	}
}
