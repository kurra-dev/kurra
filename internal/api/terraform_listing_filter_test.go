package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/blockindex"
)

// A version the tenant has been refused is left out of the lists Terraform
// resolves from, so it picks an older one instead of failing at download.
func TestTerraformMirror_VersionListsLeaveOutRefusedVersions(t *testing.T) {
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
		if strings.Contains(rec.Body.String(), `"1.0.0"`) {
			t.Fatalf("GET %s: the refused version is still listed: %s", path, rec.Body.String())
		}
	}
}
