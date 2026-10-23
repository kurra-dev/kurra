package apkhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted apk registry always streams: apk-tools cannot follow a redirect
// from a repository, so redirect delivery configured on the tenant changes
// nothing. A blocked package is served and the fact recorded, as a refusal
// would abort the whole install.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = fx.Governance()
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	e.publish(t, e.hosted, p)
	data := p.bytes()

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: string(registries.Apk),
		Do: hostedparity.Sender(e.router, "/apk/"+hostedSlug+"/"+branch+"/main/x86_64", func(r *http.Request) {
			r.SetBasicAuth("token", tokenMember)
		}),
		Artifact:      "/hello-1.0-r0.apk",
		Body:          data,
		Key:           apkpackage.PoolKey(e.hosted.ID, sha256Hex(data)),
		Metadata:      []string{"/APKINDEX.tar.gz"},
		ProxyOnly:     true,
		ServesBlocked: true,
		Flagged:       func() int { return fx.Audit.Count(audit.ActionHostedBlockedServed) },
	})
}
