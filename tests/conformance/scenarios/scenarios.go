package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// All returns every scenario, in a stable order.
func All() []*engine.Scenario {
	var all []*engine.Scenario
	all = append(all, installScenarios()...)
	all = append(all, cacheScenarios()...)
	all = append(all, failureScenarios()...)
	all = append(all, securityScenarios()...)
	all = append(all, deliveryScenarios()...)
	all = append(all, ageScenarios()...)
	all = append(all, governanceScenarios()...)
	all = append(all, advisoryScenarios()...)
	all = append(all, typosquatScenarios()...)
	all = append(all, reservationScenarios()...)
	all = append(all, settingsScenarios()...)
	all = append(all, lockfileScenarios()...)
	all = append(all, auditScenarios()...)
	all = append(all, publishScenarios()...)
	all = append(all, publishSignatureScenarios()...)
	all = append(all, publishAttestationScenarios()...)
	all = append(all, catalogScenarios()...)
	all = append(all, licenseScenarios()...)
	all = append(all, signatureScenarios()...)
	all = append(all, attestationScenarios()...)
	all = append(all, bundleScenarios()...)
	all = append(all, notationScenarios()...)
	all = append(all, tenancyScenarios()...)
	return all
}

// forgedToken is a token kurra never issued.
func forgedToken() stack.Token {
	return stack.Token{Plaintext: "kurra_forged_0000000000000000000000000000"}
}
