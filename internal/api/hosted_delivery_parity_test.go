package api_test

import (
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Every hosted ecosystem serves its stored files through api.ServeHostedFile,
// and each proves it against the shared delivery contract in
// internal/hostedparity: a 307 to storage in redirect mode, the bytes in proxy
// mode, ranges, no redirect for metadata or HEAD, and a governance refusal in
// both modes. The ecosystems' routers and fixtures live in their own
// packages, so the parity cases run there; this table keeps the list honest.
//
// docker and helm are OCI registries, which serve through the OCI wire
// protocol and are covered by their own packages.
var hostedParityTests = map[ecosystem.Ecosystem]string{
	registries.NPM:       "../npmhosted/delivery_parity_test.go",
	registries.PyPI:      "../pypihosted/delivery_parity_test.go",
	registries.Maven:     "../mavenhosted/delivery_parity_test.go",
	registries.NuGet:     "../nugethosted/delivery_parity_test.go",
	registries.Go:        "../gomodhosted/delivery_parity_test.go",
	registries.RubyGems:  "../rubygemshosted/delivery_parity_test.go",
	registries.Composer:  "../composerhosted/delivery_parity_test.go",
	registries.Terraform: "../terraformhosted/delivery_parity_test.go",
	registries.Apt:       "../apthosted/delivery_parity_test.go",
	registries.RPM:       "../rpmhosted/delivery_parity_test.go",
	registries.Apk:       "../apkhosted/delivery_parity_test.go",
	registries.Cargo:     "../cargohosted/delivery_parity_test.go",
}

// hostedParityPending are hosted ecosystems whose parity test is not written
// yet: the test fails once the file exists, so the entry cannot go stale.
var hostedParityPending = map[ecosystem.Ecosystem]string{}

var hostedParityOCI = map[ecosystem.Ecosystem]bool{registries.Docker: true, registries.Helm: true}

func TestHostedDeliveryParityCoversEveryHostedEcosystem(t *testing.T) {
	for _, eco := range ecosystem.All {
		if hostedParityOCI[eco] {
			continue
		}
		_, covered := hostedParityTests[eco]
		_, pending := hostedParityPending[eco]
		if !covered && !pending {
			t.Errorf("hosted ecosystem %s has no delivery parity test: add it to hostedParityTests", eco)
		}
	}
	for eco, path := range hostedParityTests {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", eco, err)
			continue
		}
		if !strings.Contains(string(src), "hostedparity.Run(") {
			t.Errorf("%s: %s does not run the shared delivery contract (hostedparity.Run)", eco, path)
		}
	}
	for eco, path := range hostedParityPending {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s: %s exists; move %s to hostedParityTests", eco, path, eco)
		} else {
			t.Logf("%s: no delivery parity test yet (%s)", eco, path)
		}
	}
}
