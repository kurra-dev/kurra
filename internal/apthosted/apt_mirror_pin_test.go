package apthosted_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
)

// Two repositories offer the same package name: the tenant's own hosted
// registry (corp, version 1.0-1) and a mirror whose upstream lists a higher
// version of it (9.0-1) that the mirror refuses to serve. Unpinned, apt picks
// the higher version and the install aborts on the refusal. Pinned to the
// hosted registry's Origin, apt never asks the mirror for it.
func TestAPTMirror_PinningKeepsAptFromAskingTheMirrorForAReservedName(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.hosted, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	e.publish(t, e.signed, "stable", deb{name: "kurra-hello", version: "9.0-1", arch: "amd64"})
	e.signAndActivate(t, e.signed, "stable", s)
	chainMirror(t, e, "chain")

	e.deps.MirrorDenier = nameDenier{"kurra-hello": true}
	e.router = api.NewRouter(e.deps)

	script := fmt.Sprintf(`set -e
cat > /etc/apt/keyrings/kurra.asc <<'KEY'
%[3]s
KEY
cat > /etc/apt/sources.list.d/kurra.list <<'LIST'
deb [trusted=yes] http://%[1]s/apt/corp/ stable main
deb [signed-by=/etc/apt/keyrings/kurra.asc] http://%[1]s/apt/chain/ stable main
LIST
mkdir -p /etc/apt/auth.conf.d
cat > /etc/apt/auth.conf.d/kurra.conf <<'AUTH'
machine http://%[1]s/apt/corp/ login x password %[2]s
machine http://%[1]s/apt/chain/ login x password %[2]s
AUTH
apt-get update
`, c.host, tokenMember, string(s.public(t)))
	if out, err := c.exec(script); err != nil {
		t.Fatalf("configure: %s", aptFailure(c, err, out))
	}

	out, _ := c.exec("apt-cache policy kurra-hello 2>&1; apt-get install -y kurra-hello 2>&1; echo exit=$?")
	if !strings.Contains(out, "Candidate: 9.0-1") || !strings.Contains(out, "exit=100") {
		t.Fatalf("unpinned, apt should pick the mirror's higher version and abort:\n%s", out)
	}
	if !strings.Contains(c.requested(), "403 GET /apt/chain/pool/k/kurra-hello/kurra-hello_9.0-1_amd64.deb") {
		t.Errorf("the mirror did not refuse the package:\n%s", c.requested())
	}

	out, err := c.exec(`set -e
cat > /etc/apt/preferences.d/kurra <<'PIN'
Package: kurra-hello
Pin: release o=corp
Pin-Priority: 1001
PIN
apt-cache policy kurra-hello
apt-get install -y kurra-hello
dpkg -s kurra-hello | grep -E '^(Version|Status):'
`)
	if err != nil {
		t.Fatalf("pinned: %s", aptFailure(c, err, out))
	}
	if !strings.Contains(out, "Version: 1.0-1") || !strings.Contains(out, "Status: install ok installed") {
		t.Errorf("pinned install:\n%s", out)
	}
	reqs := c.requested()
	if strings.Count(reqs, "403 GET /apt/chain/pool/k/kurra-hello/kurra-hello_9.0-1_amd64.deb") != 1 {
		t.Errorf("the pinned install still asked the mirror for the package:\n%s", reqs)
	}
	if !strings.Contains(reqs, "200 GET /apt/corp/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb") {
		t.Errorf("the hosted package was not downloaded:\n%s", reqs)
	}
}
