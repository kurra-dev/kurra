package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/blockindex"
)

// A version the tenant has been refused stays in the lists Terraform resolves
// from, so a request for it is refused with the reason at download.
func TestTerraformMirror_VersionListsKeepRefusedVersions(t *testing.T) {
	env := newTFMirrorEnv(t)
	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/modules/v1/acme/vpc/aws/versions",
	} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"1.0.0"`) {
			t.Fatalf("GET %s before: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}

	env.deps.BlockedArtifacts = &fakeBlockedStore{active: []blockindex.RefusedFile{{Version: "1.0.0"}}}
	env.rebuild()
	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/modules/v1/acme/vpc/aws/versions",
	} {
		rec := env.get(tfHostA, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"1.0.0"`) {
			t.Fatalf("GET %s: the refused version must stay listed: %s", path, rec.Body.String())
		}
	}
}
