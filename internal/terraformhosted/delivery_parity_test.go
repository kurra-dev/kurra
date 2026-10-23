package terraformhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// A hosted Terraform registry serves its module archives like every hosted
// ecosystem does: a 307 to storage in redirect mode, the bytes otherwise, and
// its version documents always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	archive := moduleArchive(t, "parity")
	e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: string(registries.Terraform),
		Do: hostedparity.Sender(e.host, "", func(r *http.Request) {
			r.Host = e.hosted.Hostname
			r.Header.Set("Authorization", "Bearer "+tokenOwner)
		}),
		Artifact: archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0"),
		Body:     archive,
		Key:      terraformpackage.BlobKey(hostedID, sha256Hex(archive)),
		Metadata: []string{versionsPath(nsAcme, modVPC, sysAWS)},
	})
}
