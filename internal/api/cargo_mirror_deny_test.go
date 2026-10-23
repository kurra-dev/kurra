package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

func cargoDenyEnv(t *testing.T, denied ...string) (*cargoMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newCargoMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// A denied crate is a 403 with a plain-text reason on the index and download
// routes, without any request to the upstream.
func TestCargoMirrorDeny_RefusesEveryReadRoute(t *testing.T) {
	env, den := cargoDenyEnv(t, "foo")

	for _, path := range []string{
		"/cargo/mirror-a/3/f/foo",
		"/cargo/mirror-a/api/v1/crates/foo/1.0.0/download",
	} {
		rec := env.get(path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("GET %s: Content-Type = %q, want plain text", path, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "reserved by a hosted registry") {
			t.Fatalf("GET %s: body %q does not say the crate is reserved", path, body)
		}
		if strings.Contains(body, "t1") || strings.Contains(body, "mirror-a") {
			t.Fatalf("GET %s: body %q names a tenant or registry", path, body)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("a denied crate reached the upstream %d times", env.a.totalHits())
	}

	// The lookup is tenant-scoped, made for cargo with the crate name and the
	// registry's addressing.
	if len(den.calls) == 0 {
		t.Fatal("no deny lookup was made")
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != string(ecosystem.Cargo) || c.name != "foo" || c.addressing != registries.AddressingPath {
			t.Fatalf("deny lookup = %+v", c)
		}
	}
}

// The deny decision for a name is the same however its case or its - and _
// are spelled: the lookup is the denier's, which folds them, and the handler
// asks it about the name as the request spelled it.
func TestCargoMirrorDeny_FoldsCaseAndSeparators(t *testing.T) {
	for _, name := range []string{"Foo_Bar", "foo_bar", "FOO-BAR"} {
		if got := reservations.NormalizeName(ecosystem.Cargo, name); got != "foo-bar" {
			t.Errorf("NormalizeName(%q) = %q, want foo-bar", name, got)
		}
	}
	env, den := cargoDenyEnv(t)
	env.get("/cargo/mirror-a/api/v1/crates/Foo_Bar/1.0.0/download")
	if len(den.calls) != 1 || den.calls[0].name != "Foo_Bar" {
		t.Fatalf("deny lookups = %+v, want one for the name as sent", den.calls)
	}
}

// A crate cached before its name was reserved is not served afterwards, and is
// served again once the denial is lifted. A stale index file is blocked the
// same way.
func TestCargoMirrorDeny_BlocksCachedContent(t *testing.T) {
	env, den := cargoDenyEnv(t)
	download := "/cargo/mirror-a/api/v1/crates/foo/1.0.0/download"
	index := "/cargo/mirror-a/3/f/foo"
	if rec := env.get(download); rec.Code != http.StatusOK {
		t.Fatalf("download: status = %d", rec.Code)
	}
	if rec := env.get(index); rec.Code != http.StatusOK {
		t.Fatalf("index: status = %d", rec.Code)
	}
	env.a.index.Close()

	den.setDenied("foo")
	for _, path := range []string{download, index} {
		if rec := env.get(path); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s while denied: status = %d, want 403", path, rec.Code)
		}
	}
	den.setDenied()
	if rec := env.get(download); rec.Code != http.StatusOK {
		t.Fatalf("download after release: status = %d, want 200", rec.Code)
	}
	if rec := env.get(index); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("index after release: status = %d, want the stale copy", rec.Code)
	}
}

// With the upstream down, a name that is not denied is still served stale
// while a denied one is refused.
func TestCargoMirrorDeny_StaleIndexStillServedForOtherNames(t *testing.T) {
	env, _ := cargoDenyEnv(t, "bar")
	if rec := env.get("/cargo/mirror-a/3/f/foo"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.index.Close()

	if rec := env.get("/cargo/mirror-a/3/f/foo"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("foo: status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get("/cargo/mirror-a/3/b/bar"); rec.Code != http.StatusForbidden {
		t.Fatalf("bar: status = %d, want 403", rec.Code)
	}
}

// A failed lookup refuses (502) instead of serving a name that might be
// hosted here.
func TestCargoMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := cargoDenyEnv(t)
	den.err = errors.New("db down")
	for _, path := range []string{"/cargo/mirror-a/3/f/foo", "/cargo/mirror-a/api/v1/crates/foo/1.0.0/download"} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream after a failed lookup", env.a.totalHits())
	}
}

// config.json names no crate, so a denial does not touch it.
func TestCargoMirrorDeny_ConfigIsNotDenied(t *testing.T) {
	env, _ := cargoDenyEnv(t, "foo")
	if rec := env.get("/cargo/mirror-a/config.json"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}
