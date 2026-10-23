package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

func TestMavenDenyNames(t *testing.T) {
	for path, want := range map[string][]string{
		"maven-metadata.xml":                           nil,
		"org/maven-metadata.xml":                       {"org"},
		"org/acme/maven-metadata.xml":                  {"org.acme", "org:acme"},
		"org/acme/lib/maven-metadata.xml":              {"org.acme.lib", "org.acme:lib", "org:acme"},
		"org/acme/lib/1.0/lib-1.0.jar":                 {"org.acme.lib.1.0", "org.acme.lib:1.0", "org.acme:lib"},
		"org/acme/lib/1.0-SNAPSHOT/maven-metadata.xml": {"org.acme.lib.1.0-SNAPSHOT", "org.acme.lib:1.0-SNAPSHOT", "org.acme:lib"},
	} {
		if got := mavenDenyNames(path); !reflect.DeepEqual(got, want) {
			t.Errorf("mavenDenyNames(%q) = %v, want %v", path, got, want)
		}
	}
}

func mavenDenyEnv(t *testing.T, denied ...string) (*mavenMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newMavenMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// A denied artifact is a 403 with the reason as a problem document (the shape
// Maven prints) on the artifact and metadata routes, without any request to the
// upstream.
func TestMavenMirrorDeny_RefusesEveryReadRoute(t *testing.T) {
	env, den := mavenDenyEnv(t, "org.acme:lib")

	for _, path := range []string{mavenLibJar, mavenLibMeta, "org/acme/lib/1.0/lib-1.0.jar.sha1", "org/acme/lib/1.0/maven-metadata.xml", "org/acme/lib/maven-metadata.xml.sha1"} {
		rec := env.get("/maven/mirror-a/" + path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Fatalf("GET %s: Content-Type = %q, want application/problem+json", path, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "reserved by a hosted registry") {
			t.Fatalf("GET %s: body %q does not say the name is reserved", path, body)
		}
		for _, leak := range []string{"t1", "mirror-a", "org.acme", "lib"} {
			if strings.Contains(body, leak) {
				t.Fatalf("GET %s: body %q names %q", path, body, leak)
			}
		}
	}
	if n := env.a.hits.Load(); n != 0 {
		t.Fatalf("a denied artifact reached the upstream %d times", n)
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != string(ecosystem.Maven) || c.addressing != registries.AddressingPath {
			t.Fatalf("deny lookup = %+v", c)
		}
	}
}

// A copy cached before the name was reserved is not served afterwards, and is
// served again once the denial is lifted. A stale metadata file is blocked the
// same way.
func TestMavenMirrorDeny_BlocksCachedContent(t *testing.T) {
	env, den := mavenDenyEnv(t)
	jar, meta := "/maven/mirror-a/"+mavenLibJar, "/maven/mirror-a/"+mavenLibMeta
	if rec := env.get(jar); rec.Code != http.StatusOK {
		t.Fatalf("jar: status = %d", rec.Code)
	}
	if rec := env.get(meta); rec.Code != http.StatusOK {
		t.Fatalf("metadata: status = %d", rec.Code)
	}
	env.a.srv.Close()

	den.setDenied("org.acme:lib")
	for _, path := range []string{jar, meta} {
		if rec := env.get(path); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s while denied: status = %d, want 403", path, rec.Code)
		}
	}
	den.setDenied()
	if rec := env.get(jar); rec.Code != http.StatusOK {
		t.Fatalf("jar after release: status = %d, want 200", rec.Code)
	}
	if rec := env.get(meta); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("metadata after release: status = %d, want the stale copy", rec.Code)
	}
}

// With the upstream down, metadata of a name that is not denied is still
// served stale while a denied one is refused.
func TestMavenMirrorDeny_StaleMetadataStillServedForOtherNames(t *testing.T) {
	env, _ := mavenDenyEnv(t, "org.other:util")
	if rec := env.get("/maven/mirror-a/" + mavenLibMeta); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.srv.Close()

	if rec := env.get("/maven/mirror-a/" + mavenLibMeta); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("lib: status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get("/maven/mirror-a/" + mavenOtherMeta); rec.Code != http.StatusForbidden {
		t.Fatalf("util: status = %d, want 403", rec.Code)
	}
}

// A failed lookup refuses (502) instead of serving a name that might be
// hosted here.
func TestMavenMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := mavenDenyEnv(t)
	den.err = errors.New("db down")
	for _, path := range []string{mavenLibJar, mavenLibMeta} {
		if rec := env.get("/maven/mirror-a/" + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if n := env.a.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream after a failed lookup", n)
	}
}

// The passed-through .meta/prefixes.txt is the upstream's file, denied prefixes
// included; the request for a denied path that follows from it is refused.
func TestMavenMirrorDeny_PrefixesFileStaysVisible(t *testing.T) {
	env, _ := mavenDenyEnv(t, "org.acme.lib", "org.acme:lib")
	rec := env.get("/maven/mirror-a/.meta/prefixes.txt")
	if rec.Code != http.StatusOK || rec.Body.String() != "org/acme\norg/other\n" {
		t.Fatalf("prefixes.txt: status = %d, body = %q, want the upstream's file unmodified", rec.Code, rec.Body.String())
	}
	if rec := env.get("/maven/mirror-a/" + mavenLibJar); rec.Code != http.StatusForbidden {
		t.Fatalf("denied artifact: status = %d, want 403", rec.Code)
	}
}

// mavenReservedEnv is a mirror env whose deny list is the real one: the
// tenant's hosted registry reserves the group org.acme and has ever hosted the
// artifact org.other:util.
func mavenReservedEnv(t *testing.T) (*mavenMirrorEnv, *reservationstest.EverHosted) {
	t.Helper()
	env := newMavenMirrorEnv(t)
	ctx := context.Background()
	hosted, err := env.store.Create(ctx, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Maven, Kind: registries.KindHosted, Slug: "internal", DisplayName: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	rs := &reservationstest.Reservations{Regs: env.store}
	if _, err := rs.Add(ctx, "t1", hosted.ID, "org.acme", "tester"); err != nil {
		t.Fatal(err)
	}
	eh := &reservationstest.EverHosted{}
	if _, _, err := eh.RecordPublish(ctx, "t1", ecosystem.Maven, "org.other:util", hosted.ID); err != nil {
		t.Fatal(err)
	}
	env.deps.MirrorDenier = reservations.NewDenier(rs, eh, reservations.WithDenyTTL(0))
	return env, eh
}

// The deny list reads the path's raw directories: a group reservation covers
// the group and everything below it on a segment boundary, an ever-hosted
// artifact only that artifact (its metadata, its version directories and their
// files), and a path that reads as both a group and an artifact is denied
// under either reading.
func TestMavenMirrorDeny_ReservationsAndEverHostedOnRawPaths(t *testing.T) {
	env, _ := mavenReservedEnv(t)

	denied := []string{
		// Group reservation org.acme: the group, an artifact and a version
		// of it, a deeper group, and the ambiguous directory.
		"org/acme/maven-metadata.xml",
		mavenLibMeta,
		mavenLibJar,
		"org/acme/lib/1.0/maven-metadata.xml",
		"org/acme/lib/1.0/lib-1.0.pom.sha1",
		"org/acme/billing/deep/maven-metadata.xml",
		// Ever-hosted artifact org.other:util.
		mavenOtherMeta,
		"org/other/util/maven-metadata.xml.sha1",
		mavenOtherJar,
		"org/other/util/2.0/maven-metadata.xml",
	}
	for _, path := range denied {
		if rec := env.get("/maven/mirror-b/" + path); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s: status = %d, want 403", path, rec.Code)
		}
	}
	if n := env.b.hits.Load(); n != 0 {
		t.Fatalf("denied paths reached the upstream %d times", n)
	}

	served := []string{
		// A different group sharing no segment-bounded prefix.
		"org/acmeco/lib/1.0/lib-1.0.jar",
		// Another artifact of the group that hosts org.other:util, and one
		// of a deeper group that merely shares its name.
		"org/other/util2/1.0/util2-1.0.jar",
		"org/other/util/sub/1.0/sub-1.0.jar",
		"org/other/maven-metadata.xml",
	}
	for _, path := range served {
		before := env.b.hits.Load()
		rec := env.get("/maven/mirror-b/" + path)
		if rec.Code == http.StatusForbidden || env.b.hits.Load() == before {
			t.Errorf("GET %s: status = %d, upstream hits +%d, want it asked", path, rec.Code, env.b.hits.Load()-before)
		}
	}
}

// Releasing an ever-hosted artifact serves it again while a reservation that
// covers it still denies it.
func TestMavenMirrorDeny_ReleasedEverHostedIsServedAgain(t *testing.T) {
	env, eh := mavenReservedEnv(t)
	if rec := env.get("/maven/mirror-b/" + mavenOtherJar); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if _, err := eh.Remove(context.Background(), "t1", ecosystem.Maven, "org.other:util"); err != nil {
		t.Fatal(err)
	}
	if rec := env.get("/maven/mirror-b/" + mavenOtherJar); rec.Code != http.StatusOK {
		t.Fatalf("after release: status = %d, want 200", rec.Code)
	}
	if rec := env.get("/maven/mirror-b/" + mavenLibJar); rec.Code != http.StatusForbidden {
		t.Fatalf("reserved group: status = %d, want 403", rec.Code)
	}
}
