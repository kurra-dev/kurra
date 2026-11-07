package pypihosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/pypipackage"
)

// A hosted PyPI registry serves its files like every hosted ecosystem does: a
// 307 to storage in redirect mode, the bytes otherwise, and its index always
// streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.deps.Gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	spec := uploadSpec{}.filled()
	mustUpload(t, router, spec)
	sha, _, _ := digests(spec.content)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.PyPI,
		Do: hostedparity.Sender(router, "/pypi/"+hostedSlug, func(r *http.Request) {
			r.SetBasicAuth("__token__", "kurra_test")
		}),
		Artifact: "/files/my-package/" + spec.filename,
		Body:     spec.content,
		Key:      pypipackage.BlobKey(hostedID, sha),
		Metadata: []string{"/simple/my-package/", "/simple/"},
	})
}
