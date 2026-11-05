package api

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The console judges a cached file (release age, signature status) with the
// adapter of the mirror that fetched it. An ecosystem the factories do not
// build one for reads as "nothing to verify", which is how a new mirror ecosystem
// would silently drop out of the console. Every ecosystem gets one, unless it
// is listed here with what that costs.
func TestConsoleAdapterFactoriesCoverEveryMirror(t *testing.T) {
	knownGaps := map[ecosystem.Ecosystem]string{
		ecosystem.Terraform: "the console builds no adapter for a Terraform mirror, so a cached file shows no release age and no signature status",
		ecosystem.Homebrew:  "homebrew checks neither release age nor registry signatures, so a cached bottle has nothing for the console to judge",
	}

	type shape struct {
		name string
		reg  registries.Registry
	}
	var shapes []shape
	for _, eco := range ecosystem.All {
		reg := registries.Registry{
			ID: "r1", TenantID: "t1", Ecosystem: eco, Kind: registries.KindMirror,
			UpstreamURL: "https://x.test",
		}
		reg.Addressing, _ = registries.AddressingFor(eco, reg.Settings)
		shapes = append(shapes, shape{string(eco), reg})
	}
	// A Helm mirror is a classic chart repository or, with "oci", an OCI
	// registry; the factories take a different branch for each.
	ociHelm := registries.Registry{
		ID: "r1", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindMirror,
		UpstreamURL: "https://x.test", Settings: map[string]any{registries.SettingHelmOCI: true},
	}
	ociHelm.Addressing, _ = registries.AddressingFor(ociHelm.Ecosystem, ociHelm.Settings)
	shapes = append(shapes, shape{"helm (oci)", ociHelm})

	for _, s := range shapes {
		t.Run(s.name, func(t *testing.T) {
			adapter, ok := mirrorVerifierAdapter(Deps{}, s.reg)
			reason, gap := knownGaps[s.reg.Ecosystem]
			switch {
			case gap && (ok || adapter != nil):
				t.Errorf("%s now has an adapter; remove it from knownGaps (%s)", s.name, reason)
			case !gap && !ok:
				t.Errorf("mirrorVerifierAdapter builds no adapter for a %s mirror: its cached files would show no release age or signature status", s.name)
			case !gap && adapter == nil:
				t.Errorf("mirrorVerifierAdapter reports ok for %s with a nil adapter", s.name)
			}
		})
	}

	for eco := range knownGaps {
		if !registries.ValidEcosystem(string(eco)) {
			t.Errorf("knownGaps names %q, which is not an ecosystem", eco)
		}
	}
}
