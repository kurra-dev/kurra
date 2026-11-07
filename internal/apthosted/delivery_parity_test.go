package apthosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
)

// A hosted apt registry serves its .deb files like every hosted ecosystem
// does: a 307 to storage in redirect mode, the bytes otherwise, and its
// indexes always streamed. A blocked package is the exception: it is served,
// as a refusal would abort the whole install, and the fact is recorded.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = fx.Governance()
	d := deb{name: "hello", version: "1.0", arch: "amd64"}
	e.publish(t, e.hosted, "stable", d)
	data := d.bytes()

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.Apt,
		Do: hostedparity.Sender(e.router, "/apt/"+hostedSlug, func(r *http.Request) {
			r.SetBasicAuth("token", tokenMember)
		}),
		Artifact:      "/pool/h/hello/hello_1.0_amd64.deb",
		Body:          data,
		Key:           aptpackage.PoolKey(e.hosted.ID, sha256Hex(data)),
		Metadata:      []string{"/dists/stable/Release", "/dists/stable/InRelease", "/dists/stable/main/binary-amd64/Packages.gz"},
		ServesBlocked: true,
		Flagged:       func() int { return fx.Audit.Count(audit.ActionHostedBlockedServed) },
	})
}
