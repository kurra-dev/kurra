package npmhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
)

// A hosted npm registry serves its tarballs like every hosted ecosystem does:
// a 307 to storage in redirect mode, the bytes otherwise, and its packuments
// always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	env := newNpmEnv(t)
	fx := hostedparity.Install(env.deps.Gateway)
	handler := env.deps.NpmHosted.(*npmhosted.Handler)
	handler.Usage = fx.Usage
	handler.Governance = nil
	router := api.NewRouter(env.deps)
	const tarball = "tarball-bytes"
	if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", tarball)); rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.NPM,
		Do:        hostedparity.Sender(router, "/npm/"+hostedSlug, hostedparity.Bearer("kurra_test")),
		Artifact:  "/left-pad/-/left-pad-1.0.0.tgz",
		Body:      []byte(tarball),
		Key:       npmpackage.TarballKey(hostedID, "left-pad", "1.0.0"),
		Metadata:  []string{"/left-pad", "/left-pad/1.0.0"},
	})
}
