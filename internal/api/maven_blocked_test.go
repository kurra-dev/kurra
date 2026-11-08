package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// mavenLibBlocklist blocks the named versions of org.acme:lib.
type mavenLibBlocklist map[string]bool

func (b mavenLibBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Ecosystem == "maven" && art.Name == "org.acme:lib" && b[art.Version] {
		return policy.Verdict{Decision: policy.Block}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

const mavenListing = `<?xml version="1.0" encoding="UTF-8"?>
<metadata>
  <groupId>org.acme</groupId>
  <artifactId>lib</artifactId>
  <versioning>
    <latest>1.2</latest>
    <release>1.2</release>
    <versions>
      <version>1.0</version>
      <version>1.1</version>
      <version>1.2</version>
    </versions>
    <lastUpdated>20260101000000</lastUpdated>
  </versioning>
</metadata>
`

func newBlockedMavenEnv(t *testing.T, blocked mavenLibBlocklist) *mavenMirrorEnv {
	t.Helper()
	env := newMavenMirrorEnv(t)
	env.a.metadataXML.Store(mavenListing)
	if blocked != nil {
		env.deps.Gateway.Blocklist = blocked
	}
	return env
}

func TestMavenMirror_BlockedVersionsLeaveTheListing(t *testing.T) {
	env := newBlockedMavenEnv(t, mavenLibBlocklist{"1.2": true})
	rec := env.get("/maven/mirror-a/" + mavenLibMeta)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	want := strings.NewReplacer(
		"    <latest>1.2</latest>", "    <latest>1.1</latest>",
		"    <release>1.2</release>", "    <release>1.1</release>",
		"      <version>1.2</version>\n", "",
	).Replace(mavenListing)
	if rec.Body.String() != want {
		t.Fatalf("body =\n%s\nwant\n%s", rec.Body.String(), want)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(want)) {
		t.Fatalf("Content-Length = %s, want %d", got, len(want))
	}
}

func TestMavenMirror_BlockedMiddleVersionKeepsLatestAndRelease(t *testing.T) {
	env := newBlockedMavenEnv(t, mavenLibBlocklist{"1.1": true})
	body := env.get("/maven/mirror-a/" + mavenLibMeta).Body.String()
	if strings.Contains(body, "<version>1.1</version>") || !strings.Contains(body, "<version>1.0</version>") ||
		!strings.Contains(body, "<latest>1.2</latest>") || !strings.Contains(body, "<release>1.2</release>") {
		t.Fatalf("body = %s", body)
	}
}

func TestMavenMirror_AllVersionsBlockedDropsLatestAndRelease(t *testing.T) {
	env := newBlockedMavenEnv(t, mavenLibBlocklist{"1.0": true, "1.1": true, "1.2": true})
	body := env.get("/maven/mirror-a/" + mavenLibMeta).Body.String()
	if strings.Contains(body, "<latest>") || strings.Contains(body, "<release>") || strings.Contains(body, "<version>") {
		t.Fatalf("body = %s", body)
	}
}

func TestMavenMirror_ChecksumSidecarsMatchTheFilteredListing(t *testing.T) {
	env := newBlockedMavenEnv(t, mavenLibBlocklist{"1.2": true})
	xml := env.get("/maven/mirror-a/" + mavenLibMeta).Body.Bytes()
	for _, sum := range []string{".sha1", ".sha256", ".md5"} {
		rec := env.get("/maven/mirror-a/" + mavenLibMeta + sum)
		if sum == ".md5" {
			// The fake upstream publishes no md5; there is nothing to answer.
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s: status = %d, want 404", sum, rec.Code)
			}
			continue
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", sum, rec.Code)
		}
		if got, want := strings.TrimSpace(rec.Body.String()), mavenChecksumOf(sum, xml); got != want {
			t.Fatalf("%s = %s, want %s", sum, got, want)
		}
	}
}

func TestMavenMirror_NothingBlockedServesTheListingUnchanged(t *testing.T) {
	for name, blocked := range map[string]mavenLibBlocklist{"no blocklist": nil, "other version": {"9.9": true}} {
		t.Run(name, func(t *testing.T) {
			env := newBlockedMavenEnv(t, blocked)
			if got := env.get("/maven/mirror-a/" + mavenLibMeta).Body.String(); got != mavenListing {
				t.Fatalf("body = %q", got)
			}
			rec := env.get("/maven/mirror-a/" + mavenLibMeta + ".sha1")
			if got, want := rec.Body.String(), mavenChecksumOf(".sha1", []byte(mavenListing)); got != want {
				t.Fatalf("sha1 = %q, want upstream's %q", got, want)
			}
		})
	}
}
