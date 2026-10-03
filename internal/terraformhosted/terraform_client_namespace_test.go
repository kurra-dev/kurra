package terraformhosted_test

import (
	"fmt"
	"strings"
	"testing"
)

// Terraform and OpenTofu have no publish command, so the refusals a client
// shows are the mirror's: a namespace reserved on a hosted registry of the
// organisation is a 403 on every mirror of the tenant, and both clients fail
// init with that status. A name outside the reservation is not refused.
func TestClient_MirrorRefusesAReservedNamespace(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		e.mustReserve(t, e.hosted.ID, "acme")
		hostport, ca := tlsRegistryFor(t, e, e.mirror)

		eachClient(t, func(t *testing.T, name, image, entrypoint string) {
			c := newClient(t, image, entrypoint, hostport, ca, tokenOwner)
			moduleSource := func(ns string) string {
				return fmt.Sprintf("module \"m\" {\n  source  = %q\n  version = \"1.0.0\"\n}\n", hostport+"/"+ns+"/vpc/aws")
			}
			providerSource := func(ns string) string {
				return fmt.Sprintf("terraform {\n  required_providers {\n    random = {\n      source  = %q\n      version = \"1.0.0\"\n    }\n  }\n}\n", hostport+"/"+ns+"/random")
			}

			// The clients print neither the registry's message nor, for a
			// provider, the status: a module's 403 is shown as a status line,
			// a provider's as rejected credentials.
			const moduleMark, providerMark = "403 Forbidden", "rejected the given authentication credentials"
			for _, tc := range []struct {
				what, config, mark string
				reserved           bool
			}{
				{"module in the reserved namespace", moduleSource("acme"), moduleMark, true},
				{"module in another namespace", moduleSource("other"), moduleMark, false},
				{"provider in the reserved namespace", providerSource("acme"), providerMark, true},
				{"provider in another namespace", providerSource("other"), providerMark, false},
			} {
				c.reset()
				c.write("main.tf", tc.config)
				out, err := c.run("init", "-no-color")
				t.Logf("%s init, %s:\n%s", name, tc.what, out)
				if err == nil {
					t.Fatalf("%s init, %s, succeeded", name, tc.what)
				}
				// Terraform wraps long lines, so compare without the breaks.
				refused := strings.Contains(strings.Join(strings.Fields(out), " "), tc.mark)
				if refused != tc.reserved {
					t.Fatalf("%s init, %s: output shows %q = %v, want %v:\n%s", name, tc.what, tc.mark, refused, tc.reserved, out)
				}
			}
		})
	})
}
