//go:build enterprise

package main

import (
	"testing"

	"github.com/kurra-dev/kurra/enterprise/licensecompliance"
	"github.com/kurra-dev/kurra/enterprise/typosquat"
	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The coverage table says what the enterprise wiring does: the ecosystems the
// license check judges (by a fetcher, or from the package file), and the ecosystems the reputation check
// has names to compare against.
func TestControlCoverageMatchesTheEnterpriseWiring(t *testing.T) {
	checker, _ := newLicenseComplianceExtension(nil, nil, nil, nil, 0)
	licensed, ok := checker.(*licensecompliance.Checker)
	if !ok {
		t.Fatalf("the license check is a %T, want *licensecompliance.Checker", checker)
	}
	seed := typosquat.LoadEmbeddedSeed()

	for _, eco := range registries.Ecosystems {
		if has := licensed.Covers(eco); has != controlcoverage.Applies(eco, controlcoverage.License) {
			t.Errorf("%s: the license check covers it: %v, but the table says it covers: %v", eco, has, !has)
		}
		if has := len(seed[eco]) > 0; has != controlcoverage.Applies(eco, controlcoverage.Reputation) {
			t.Errorf("%s: the reputation check has names: %v, but the table says it covers: %v", eco, has, !has)
		}
	}
}
