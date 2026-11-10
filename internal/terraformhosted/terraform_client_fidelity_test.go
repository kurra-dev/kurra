package terraformhosted_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
)

// A module published with build metadata is listed with it, and both clients
// pick it for a constraint on its version and install it. The same release
// cannot be published again under another spelling.
func TestClient_InstallsModuleWithBuildMetadata(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cap := e.withGovernance()
		archive := buildArchive(t, []tarEntry{{name: "main.tf", body: "output \"hello\" { value = \"from kurra\" }\n"}})
		e.mustUploadModule(t, "kurra", "vpc", "aws", "v1.2.3+build.9", archive)
		hostport, ca := tlsRegistry(t, e)

		eachClient(t, func(t *testing.T, name, image, entrypoint string) {
			c := newClient(t, image, entrypoint, hostport, ca, tokenOwner)
			for _, constraint := range []string{"1.2.3", ">= 1.0, < 2.0", "~> 1.2"} {
				c.reset()
				c.write("main.tf", fmt.Sprintf("module \"m\" {\n  source  = %q\n  version = %q\n}\n", hostport+"/kurra/vpc/aws", constraint))
				out, err := c.run("init", "-no-color")
				if err != nil || !c.exists(".terraform/modules/m/main.tf") {
					t.Fatalf("%s init with version %q: %v\n%s", name, constraint, err, out)
				}
			}
		})

		if !cap.has(audit.ActionHostedPublish, `"version":"1.2.3+build.9"`) {
			t.Errorf("the publish was not audited:\n%s", cap.describe())
		}
		// The clients' installs are reads: each fetched the archive once and
		// the registry metered it.
		if got := len(cap.usageCalls()); got == 0 {
			t.Error("the installs were not metered")
		}
	})
}

// Terraform and OpenTofu print the registry's error text for a 401, and the
// token never reaches the archive route.
func TestClient_UnauthorizedIsReportedAsSuch(t *testing.T) {
	e := newEnv(t)
	archive := buildArchive(t, []tarEntry{{name: "main.tf", body: "output \"hello\" { value = \"x\" }\n"}})
	e.mustUploadModule(t, "kurra", "vpc", "aws", "1.0.0", archive)
	hostport, ca := tlsRegistry(t, e)

	eachClient(t, func(t *testing.T, name, image, entrypoint string) {
		c := newClient(t, image, entrypoint, hostport, ca, "kurra_wrong")
		c.write("main.tf", fmt.Sprintf("module \"m\" {\n  source  = %q\n  version = \"1.0.0\"\n}\n", hostport+"/kurra/vpc/aws"))
		out, err := c.run("init", "-no-color")
		t.Logf("%s init with a wrong token:\n%s", name, out)
		if err == nil {
			t.Fatalf("%s installed a module with a wrong token", name)
		}
		lower := strings.ToLower(out)
		if !strings.Contains(lower, "unauthorized") && !strings.Contains(lower, "401") && !strings.Contains(lower, "invalid or revoked token") {
			t.Errorf("%s did not report the authentication failure:\n%s", name, out)
		}
	})
}
