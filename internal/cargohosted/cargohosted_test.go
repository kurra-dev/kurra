package cargohosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestPublish_ThenGetIndexAndDownload(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()

		crateBytes := []byte("crate-bytes")
		m := meta("left-pad", "1.0.0")
		m["deps"] = []any{map[string]any{"name": "right-pad", "version_req": "^1.0", "optional": false}}
		m["rust_version"] = "1.70"
		mustPublish(t, router, publishSpec{meta: m, crate: crateBytes})

		rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
		if len(lines) != 1 {
			t.Fatalf("expected exactly one index line, got %d: %s", len(lines), rec.Body.String())
		}
		var line map[string]any
		if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
			t.Fatalf("invalid index line JSON: %v", err)
		}
		want := sha256.Sum256(crateBytes)
		if line["cksum"] != hex.EncodeToString(want[:]) {
			t.Fatalf("index line cksum = %v, want server-computed %s", line["cksum"], hex.EncodeToString(want[:]))
		}
		if line["name"] != "left-pad" || line["vers"] != "1.0.0" || line["yanked"] != false || line["rust_version"] != "1.70" {
			t.Fatalf("index line = %v", line)
		}
		deps, ok := line["deps"].([]any)
		if !ok || len(deps) != 1 {
			t.Fatalf("index line deps = %v, want exactly one dep", line["deps"])
		}
		if dep, ok := deps[0].(map[string]any); !ok || dep["req"] != "^1.0" {
			t.Fatalf("dep's \"version_req\" wasn't remapped to \"req\": %v", deps[0])
		}

		rec = get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test")
		if rec.Code != http.StatusOK || rec.Body.String() != "crate-bytes" {
			t.Fatalf("download: status = %d, body = %q", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Length"); got != "11" {
			t.Fatalf("download Content-Length = %q, want 11", got)
		}
	})
}

// Publish metadata's dep "name" is the real package and "explicit_name_in_toml"
// the rename; the index wants the opposite: "name" is the name in Cargo.toml
// and "package" the real package.
func TestPublish_RenamedDependency_IndexLineSwapsNameAndPackage(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		m := meta("foo", "0.1.0")
		m["deps"] = []any{
			map[string]any{
				"name": "bar", "version_req": "^1.0", "features": []any{}, "optional": false,
				"default_features": true, "target": nil, "kind": "normal",
				"registry": nil, "explicit_name_in_toml": "bar2",
			},
			map[string]any{
				"name": "baz", "version_req": "^2", "features": []any{}, "optional": false,
				"default_features": true, "target": nil, "kind": "normal",
				"registry": nil, "explicit_name_in_toml": nil,
			},
		}
		mustPublish(t, router, publishSpec{meta: m})

		rec := get(router, hostedURL+"/3/f/foo", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		var line struct {
			Deps []map[string]any `json:"deps"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &line); err != nil || len(line.Deps) != 2 {
			t.Fatalf("bad index line %q: %v", rec.Body.String(), err)
		}
		renamed, plain := line.Deps[0], line.Deps[1]
		if renamed["name"] != "bar2" || renamed["package"] != "bar" {
			t.Fatalf("renamed dep: name=%v package=%v, want name=bar2 package=bar", renamed["name"], renamed["package"])
		}
		if _, ok := renamed["explicit_name_in_toml"]; ok {
			t.Fatalf("explicit_name_in_toml leaked into the index: %v", renamed)
		}
		if plain["name"] != "baz" {
			t.Fatalf("plain dep name = %v, want baz", plain["name"])
		}
		if p, ok := plain["package"]; ok && p != nil {
			t.Fatalf("plain dep carries package = %v", p)
		}
	})
}

// The index names a crate by the spelling it was published under and exists
// only at its own lowercase path, as on crates.io; downloads and publishes
// treat '-', '_' and case as one.
func TestIndex_NameSpellingAndEquivalence(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("Foo_Bar", "1.0.0")})

		rec := get(router, hostedURL+"/fo/o_/foo_bar", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), `"name":"Foo_Bar"`) {
			t.Fatalf("index line must name the crate as published: %s", rec.Body.String())
		}
		requireCargoError(t, get(router, hostedURL+"/fo/o-/foo-bar", "kurra_test"), http.StatusNotFound)

		for _, spelling := range []string{"Foo_Bar", "foo_bar", "foo-bar", "FOO-BAR"} {
			rec := get(router, hostedURL+"/api/v1/crates/"+spelling+"/1.0.0/download", "kurra_test")
			if rec.Code != http.StatusOK {
				t.Errorf("download as %q: status = %d", spelling, rec.Code)
			}
		}
		// Another version under another spelling is the same crate.
		mustPublish(t, router, publishSpec{meta: meta("foo-bar", "1.1.0")})
		rec = get(router, hostedURL+"/fo/o_/foo_bar", "kurra_test")
		if n := strings.Count(strings.TrimSpace(rec.Body.String()), "\n") + 1; n != 2 {
			t.Fatalf("index has %d lines, want 2: %s", n, rec.Body.String())
		}
		// The same version under another spelling is a duplicate.
		requireCargoError(t, publish(t, router, publishSpec{meta: meta("FOO_BAR", "1.0.0")}), http.StatusConflict)
	})
}

func TestPublish_DuplicateVersion_Returns409(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("v1")})

		rec := publish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("v2")})
		if detail := requireCargoError(t, rec, http.StatusConflict); !strings.Contains(detail, "already uploaded") {
			t.Fatalf("detail = %q", detail)
		}
		// Another spelling of the same version (build metadata) is a duplicate too.
		requireCargoError(t, publish(t, router, publishSpec{meta: meta("left-pad", "1.0.0+build"), crate: []byte("v3")}), http.StatusConflict)

		// The rejected republishes must not touch the original crate.
		rec = get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test")
		if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
			t.Fatalf("original crate after rejected republish: status = %d, body = %q, want 200 %q", rec.Code, rec.Body.String(), "v1")
		}
		// Two blobs would mean the duplicate wrote before it was refused.
		if n := e.blobs.Len(); n != 1 {
			t.Fatalf("%d objects stored, want 1", n)
		}
	})
}

func TestPublish_UnlicensedOrgForbidden(t *testing.T) {
	e := newEnv(t)
	e.ent.licensed.Store(false)
	rec := publish(t, e.router(), publishSpec{meta: meta("left-pad", "1.0.0")})
	if detail := requireCargoError(t, rec, http.StatusForbidden); !strings.Contains(detail, "not licensed") {
		t.Fatalf("detail = %q", detail)
	}
	if e.blobs.Len() != 0 {
		t.Fatal("a refused publish stored something")
	}
}

// A license that lapses after publishing refuses new publishes but keeps
// serving the index and crate, and still lets the tenant yank and unyank.
func TestLapsedLicenseRefusesPublishKeepsReadsAndYank(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("v1")})

		e.ent.licensed.Store(false)

		rec := publish(t, router, publishSpec{meta: meta("left-pad", "1.1.0"), crate: []byte("v2")})
		if detail := requireCargoError(t, rec, http.StatusForbidden); !strings.Contains(detail, "not licensed") {
			t.Fatalf("detail = %q", detail)
		}
		rec = get(router, hostedURL+"/le/ft/left-pad", "kurra_test")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"vers":"1.0.0"`) || strings.Contains(rec.Body.String(), "1.1.0") {
			t.Fatalf("index after lapse: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		rec = get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test")
		if rec.Code != http.StatusOK || rec.Body.String() != "v1" {
			t.Fatalf("download after lapse: status = %d, body = %q", rec.Code, rec.Body.String())
		}
		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/left-pad/1.0.0/yank", tokenAdmin, nil), http.StatusOK)
		requireStatus(t, doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/left-pad/1.0.0/unyank", tokenAdmin, nil), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/config.json", "kurra_test"), http.StatusOK)
	})
}

func TestYankUnyank_FlipsIndexLine(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("v1")})
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.1.0"), crate: []byte("v2")})

		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/left-pad/1.0.0/yank", tokenAdmin, nil), http.StatusOK)
		rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test")
		lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], `"yanked":true`) || !strings.Contains(lines[1], `"yanked":false`) {
			t.Fatalf("expected only 1.0.0 yanked, got %s", rec.Body.String())
		}
		// A yanked version stays downloadable, so existing lockfiles build.
		if rec := get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("download of a yanked version: status = %d", rec.Code)
		}

		requireStatus(t, doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/left-pad/1.0.0/unyank", tokenAdmin, nil), http.StatusOK)
		if rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test"); strings.Contains(rec.Body.String(), `"yanked":true`) {
			t.Fatalf("expected no yanked line after unyank, got %s", rec.Body.String())
		}
		requireCargoError(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/left-pad/9.9.9/yank", tokenAdmin, nil), http.StatusNotFound)
		requireCargoError(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/nope/1.0.0/yank", tokenAdmin, nil), http.StatusNotFound)
	})
}

// config.json of a hosted registry is generated: dl and api sit under the
// registry's own URL, built on the configured base URL and never the request's
// Host, and auth-required keeps cargo sending its token.
func TestConfigJSON_HostedRegistry(t *testing.T) {
	e := newEnv(t)
	router := e.router()

	req := httptest.NewRequest(http.MethodGet, hostedURL+"/config.json", nil)
	req.Host = "evil.example"
	req.Header.Set("Authorization", "kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	requireStatus(t, rec, http.StatusOK)

	var cfg map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("config.json: %v", err)
	}
	if cfg["dl"] != publicBase+"/cargo/main/api/v1/crates" || cfg["api"] != publicBase+"/cargo/main" || cfg["auth-required"] != true {
		t.Fatalf("config = %v", cfg)
	}
	if strings.Contains(rec.Body.String(), "evil.example") || strings.Contains(rec.Body.String(), "crates.io") {
		t.Fatalf("config leaked a host it should not name: %s", rec.Body.String())
	}
	if e.upstreamHits.Load() != 0 {
		t.Fatal("a hosted registry's config reached an upstream")
	}
}

// A hosted registry never falls through to an upstream: a crate it does not
// have, a version it does not have and a crate that exists only upstream are
// all 404, and no request reaches the upstream.
func TestHostedMiss_IsA404AndNeverReachesAnUpstream(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})

		// "foo" exists on the fake crates.io, not in the hosted registry.
		requireCargoError(t, get(router, hostedURL+"/3/f/foo", "kurra_test"), http.StatusNotFound)
		requireCargoError(t, get(router, hostedURL+"/api/v1/crates/foo/1.0.0/download", "kurra_test"), http.StatusNotFound)
		requireCargoError(t, get(router, hostedURL+"/api/v1/crates/left-pad/9.9.9/download", "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/xx/yy/nothere", "kurra_test"), http.StatusNotFound)
		// A malformed index path is a 404 too.
		requireStatus(t, get(router, hostedURL+"/zz/left-pad", "kurra_test"), http.StatusNotFound)

		if n := e.upstreamHits.Load(); n != 0 {
			t.Fatalf("%d requests reached the upstream, want 0", n)
		}
	})
}

// The unprefixed routes of earlier versions are gone, and nothing they would
// have done happens.
func TestUnprefixedRoutesAreGone(t *testing.T) {
	e := newEnv(t)
	router := e.router()

	requireStatus(t, get(router, "/cargo/config.json", "kurra_test"), http.StatusNotFound)
	requireStatus(t, get(router, "/cargo/le/ft/left-pad", "kurra_test"), http.StatusNotFound)
	requireStatus(t, get(router, "/cargo/api/v1/crates/left-pad/1.0.0/download", "kurra_test"), http.StatusNotFound)
	rec := doCargoRequest(router, http.MethodPut, "/cargo/api/v1/crates/new", "kurra_test", buildPublishBody(t, meta("left-pad", "1.0.0"), []byte("x")))
	requireStatus(t, rec, http.StatusNotFound)
	if e.blobs.Len() != 0 {
		t.Fatal("a publish to the unprefixed route stored something")
	}
	if n := e.upstreamHits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
}

func TestRegistryResolution(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})

	// An unknown slug and another tenant's slug are the same 404, in cargo's
	// error shape.
	requireCargoError(t, get(router, "/cargo/nope/config.json", "kurra_test"), http.StatusNotFound)
	requireCargoError(t, get(router, hostedURL+"/config.json", tokenOther), http.StatusNotFound)
	requireCargoError(t, get(router, hostedURL+"/le/ft/left-pad", tokenOther), http.StatusNotFound)
	requireCargoError(t, publish(t, router, publishSpec{token: tokenOther, meta: meta("intruder", "1.0.0")}), http.StatusNotFound)
	// A path that is not a registry's of this ecosystem is a 404.
	if rec := get(router, "/cargo/"+mirrorSlug+"x/config.json", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}

	// No token and a bad token are 401.
	requireStatus(t, doCargoRequest(router, http.MethodGet, hostedURL+"/config.json", "", nil), http.StatusUnauthorized)
	requireStatus(t, get(router, hostedURL+"/config.json", "kurra_bogus"), http.StatusUnauthorized)

	// A removed registry looks unknown.
	e.regs.remove(hostedID)
	requireCargoError(t, get(router, hostedURL+"/le/ft/left-pad", "kurra_test"), http.StatusNotFound)
	requireCargoError(t, publish(t, router, publishSpec{meta: meta("left-pad", "1.1.0")}), http.StatusNotFound)
}

// Reading needs a token only; writing needs the cargo:publish permission.
func TestWritesNeedThePublishPermission(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})

	requireCargoError(t, publish(t, router, publishSpec{token: tokenReader, meta: meta("other", "1.0.0")}), http.StatusForbidden)
	requireCargoError(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/left-pad/1.0.0/yank", tokenReader, nil), http.StatusForbidden)
	requireStatus(t, get(router, hostedURL+"/le/ft/left-pad", tokenReader), http.StatusOK)
	requireStatus(t, get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", tokenReader), http.StatusOK)
	if rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test"); strings.Contains(rec.Body.String(), `"yanked":true`) {
		t.Fatal("a forbidden yank took effect")
	}
}

// Yank, unyank and admin removal need cargo:delete, which cargo:publish does
// not imply; a refused yank is audited. Restore stays registries:admin.
func TestRemovalNeedsCargoDelete(t *testing.T) {
	e := newEnv(t)
	gov := &recorder{}
	e.handler.Governance = gov
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})
	yank := hostedURL + "/api/v1/crates/left-pad/1.0.0/"

	for _, c := range []struct{ method, op string }{{http.MethodDelete, "yank"}, {http.MethodPut, "unyank"}} {
		detail := requireCargoError(t, doCargoRequest(router, c.method, yank+c.op, "kurra_test", nil), http.StatusForbidden)
		if !strings.Contains(detail, string(rbac.PermissionCargoDelete)) {
			t.Fatalf("%s detail = %q", c.op, detail)
		}
		if ev := gov.last(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !strings.Contains(ev.Detail, string(rbac.PermissionCargoDelete)) {
			t.Fatalf("refused %s event = %+v", c.op, ev)
		}
	}
	if rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test"); strings.Contains(rec.Body.String(), `"yanked":true`) {
		t.Fatal("a forbidden yank took effect")
	}
	requireStatus(t, doCargoRequest(router, http.MethodDelete, yank+"yank", tokenDeleter, nil), http.StatusOK)
	requireStatus(t, doCargoRequest(router, http.MethodPut, yank+"unyank", tokenAdmin, nil), http.StatusOK)

	e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.crateURL("left-pad", "1.0.0"), "kurra_test")
	e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.crateURL("left-pad"), "kurra_test")
	e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("left-pad", "1.0.0"), tokenDeleter)
	e.mustAdmin(t, http.StatusForbidden, http.MethodPost, e.crateURL("left-pad", "1.0.0", "restore"), tokenDeleter)
	e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("left-pad", "1.0.0", "restore"), tokenAdmin)
	e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("left-pad", "1.0.0"), tokenAdmin)
}

// A mirror cannot be published to, yanked on or have owners changed.
func TestMirrorAnswers405ToWrites(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mirror := "/cargo/" + mirrorSlug

	requireCargoError(t, publish(t, router, publishSpec{slug: mirrorSlug, meta: meta("left-pad", "1.0.0")}), http.StatusMethodNotAllowed)
	requireCargoError(t, doCargoRequest(router, http.MethodDelete, mirror+"/api/v1/crates/foo/1.0.0/yank", tokenAdmin, nil), http.StatusMethodNotAllowed)
	requireCargoError(t, doCargoRequest(router, http.MethodPut, mirror+"/api/v1/crates/foo/1.0.0/unyank", tokenAdmin, nil), http.StatusMethodNotAllowed)
	requireCargoError(t, doCargoRequest(router, http.MethodPut, mirror+"/api/v1/crates/foo/owners", "kurra_test", nil), http.StatusMethodNotAllowed)
	// The permission check still comes first.
	requireCargoError(t, publish(t, router, publishSpec{slug: mirrorSlug, token: tokenReader, meta: meta("left-pad", "1.0.0")}), http.StatusForbidden)
	if e.blobs.Len() != 0 {
		t.Fatal("a refused write stored something")
	}
}

// A mirror serves its upstream's index through the same prefix scheme.
func TestMirrorServesTheUpstreamIndex(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	rec := get(router, "/cargo/"+mirrorSlug+"/3/f/foo", "kurra_test")
	requireStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"name":"foo"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if e.upstreamHits.Load() == 0 {
		t.Fatal("the mirror did not reach its upstream")
	}
	requireCargoError(t, get(router, "/cargo/"+mirrorSlug+"/api/v1/crates/foo/owners", "kurra_test"), http.StatusNotFound)
}

// The same crate name in two hosted registries of a tenant is two independent
// crates.
func TestTwoHostedRegistriesAreIndependent(t *testing.T) {
	e := newEnv(t)
	e.regs.add(registries.Registry{ID: "reg-b", TenantID: "t1", Kind: registries.KindHosted, Slug: "second", DisplayName: "second"})
	router := e.router()

	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("in-main")})
	mustPublish(t, router, publishSpec{slug: "second", meta: meta("left-pad", "1.0.0"), crate: []byte("in-second")})

	if rec := get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"); rec.Body.String() != "in-main" {
		t.Fatalf("main serves %q", rec.Body.String())
	}
	if rec := get(router, "/cargo/second/api/v1/crates/left-pad/1.0.0/download", "kurra_test"); rec.Body.String() != "in-second" {
		t.Fatalf("second serves %q", rec.Body.String())
	}
	requireStatus(t, doCargoRequest(router, http.MethodDelete, "/cargo/second/api/v1/crates/left-pad/1.0.0/yank", tokenAdmin, nil), http.StatusOK)
	if rec := get(router, hostedURL+"/le/ft/left-pad", "kurra_test"); strings.Contains(rec.Body.String(), `"yanked":true`) {
		t.Fatal("yanking in one registry yanked the other's version")
	}
	// A crate only the second registry has is a 404 in the first.
	mustPublish(t, router, publishSpec{slug: "second", meta: meta("only-second", "1.0.0")})
	requireCargoError(t, get(router, hostedURL+"/on/ly/only-second", "kurra_test"), http.StatusNotFound)
	requireStatus(t, get(router, "/cargo/second/on/ly/only-second", "kurra_test"), http.StatusOK)
}
