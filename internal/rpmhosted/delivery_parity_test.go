package rpmhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// A hosted RPM registry serves its packages like every hosted ecosystem does:
// a 307 to storage in redirect mode, the bytes otherwise, and its repodata
// always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	rpm := testRPM(t)
	e.mustUpload(t, e.hosted, rpm)
	repomd := e.getMember("/rpm/corp/repodata/repomd.xml").Body.String()

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.RPM,
		Do: hostedparity.Sender(e.router, "/rpm/"+hostedSlug, func(r *http.Request) {
			r.SetBasicAuth("token", tokenMember)
		}),
		Artifact: "/Packages/kurra-test-1.0.0-1.noarch.rpm",
		Body:     rpm,
		Key:      rpmpackage.BlobKey(e.hosted.ID, sha256Hex(rpm)),
		Metadata: []string{"/repodata/repomd.xml", "/repodata/repomd.xml.asc", "/repodata/" + metadataName(t, repomd, "primary")},
	})
}
