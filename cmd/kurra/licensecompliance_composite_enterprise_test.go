//go:build enterprise

package main

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/licensecompliance"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// denyListStore is a license policy store holding one tenant's policy.
type denyListStore struct{ pol licensecompliance.Policy }

func (s denyListStore) GetPolicy(context.Context, string) (licensecompliance.Policy, bool, error) {
	return s.pol, true, nil
}
func (s denyListStore) SetPolicy(context.Context, string, licensecompliance.Policy) (licensecompliance.Policy, error) {
	panic("not used")
}
func (s denyListStore) DeletePolicy(context.Context, string) error { panic("not used") }

var _ licensecompliance.Store = denyListStore{}

// licenseOf is a fetcher that gives every package one license.
type licenseOf string

func (l licenseOf) FetchLicense(context.Context, string, string) (string, bool, error) {
	return string(l), true, nil
}

// A license on the deny list refuses a file of each ecosystem the license check
// covers, through the composite checker the gateway asks, and a license that is
// not on it does not.
func TestCompositeBlocklistChecker_LicenseDenyListInTheNewlyCoveredEcosystems(t *testing.T) {
	files := map[string]registry.Artifact{
		// RubyGems carries the gem's name and the file in the path; the version
		// is in the file name, and a platform gem's is the version before it.
		"rubygems": {Ecosystem: "rubygems", Name: "nokogiri", Path: "gems/nokogiri-1.16.0-x86_64-linux.gem"},
		// A Composer dist is named by the mirror with the provider document's version.
		"composer": {Ecosystem: "composer", Name: "monolog/monolog", Version: "3.0.0", Path: "dist/monolog/monolog/abc123.zip"},
	}
	for ecosystem, art := range files {
		t.Run(ecosystem, func(t *testing.T) {
			check := func(license string) policy.Verdict {
				licenses := &licensecompliance.Checker{
					Store:       denyListStore{licensecompliance.Policy{Mode: licensecompliance.ModeDeny, Expressions: []string{"GPL-3.0-only"}}},
					Entitlement: alwaysLicensedEntitlement{},
					Fetchers:    map[string]licensecompliance.LicenseFetcher{ecosystem: licenseOf(license)},
				}
				composite := &compositeBlocklistChecker{manualStore: &fakeGovernanceStore{}, autos: []cache.BlocklistChecker{licenses}}
				v, err := composite.Check(context.Background(), testPrincipal(), art)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			if v := check("GPL-3.0-only"); v.Decision != policy.Block || len(v.Gates) == 0 || v.Gates[0] != policy.GateLicense {
				t.Errorf("a denied license: %+v, want a block at the license gate", v)
			}
			if v := check("MIT"); v.Decision != policy.Allow {
				t.Errorf("a license not on the deny list: %+v, want it allowed", v)
			}
		})
	}
}
