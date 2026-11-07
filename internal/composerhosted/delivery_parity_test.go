package composerhosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
)

// A hosted Composer registry serves its dist zips like every hosted ecosystem
// does: a 307 to storage in redirect mode, the bytes otherwise, and its
// package documents always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	zip := pkgZip(t, "acme/widgets")
	e.mustUpload(t, router, "1.0.0", zip)
	sum := sha256.Sum256(zip)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.Composer,
		Do: hostedparity.Sender(router, "", func(r *http.Request) {
			r.SetBasicAuth("token", "kurra_test")
		}),
		Artifact: e.zipPath(t, router, "acme/widgets", "1.0.0"),
		Body:     zip,
		Key:      composerpackage.BlobKey(hostedID, hex.EncodeToString(sum[:])),
		Metadata: []string{composerPath(hostedSlug, "p2/acme/widgets.json"), composerPath(hostedSlug, "packages.json"), composerPath(hostedSlug, "packages/list.json")},
	})
}
