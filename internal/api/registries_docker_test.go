package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// A Docker mirror takes the blob fetch mode as a setting, validated on create
// and update. The retired direct is still accepted, on create and update, and
// the API reports the mode it means: cache_first. Since the setting has one
// meaning, a change of it is no audited event of its own.
func TestRegistries_DockerBlobFetchModeSetting(t *testing.T) {
	e := newRegistryEnv(t)
	mirror := func(slug string, settings any) map[string]any {
		return map[string]any{"ecosystem": "docker", "kind": "mirror", "slug": slug, "upstream_url": "https://93.184.216.34", "settings": settings}
	}
	reported := func(t *testing.T, id string) any {
		t.Helper()
		rec := e.do(http.MethodGet, registriesPath+"/"+id, "tok-reader", nil)
		var r registries.Registry
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
			t.Fatalf("get = %d %s", rec.Code, rec.Body.String())
		}
		return r.Settings[registries.SettingBlobFetchMode]
	}

	r := e.mustCreate(t, mirror("plain", nil))
	if got, set := r.Settings[registries.SettingBlobFetchMode]; set {
		t.Fatalf("default mirror reports blob_fetch_mode = %v, want none", got)
	}

	direct := e.mustCreate(t, mirror("fast", map[string]any{"blob_fetch_mode": "direct"}))
	if got := direct.Settings[registries.SettingBlobFetchMode]; got != registries.BlobFetchCacheFirst {
		t.Fatalf("created with direct: reports %v, want cache_first", got)
	}
	if got := reported(t, direct.ID); got != registries.BlobFetchCacheFirst {
		t.Fatalf("read back: reports %v, want cache_first", got)
	}

	for name, settings := range map[string]any{
		"unknown mode":    map[string]any{"blob_fetch_mode": "stream"},
		"not a string":    map[string]any{"blob_fetch_mode": true},
		"unknown setting": map[string]any{"verify": "yes"},
	} {
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", mirror("bad", settings)); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("create with %s: status %d: %s", name, rec.Code, rec.Body.String())
		}
	}

	path := registriesPath + "/" + r.ID
	rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"settings": map[string]any{"blob_fetch_mode": "direct"}})
	var updated registries.Registry
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &updated) != nil {
		t.Fatalf("update: status %d: %s", rec.Code, rec.Body.String())
	}
	if got := updated.Settings[registries.SettingBlobFetchMode]; got != registries.BlobFetchCacheFirst {
		t.Fatalf("updated to direct: reports %v, want cache_first", got)
	}
	if n := countAction(e.auditActions(), audit.ActionRegistryBlobFetchMode); n != 0 {
		t.Fatalf("%d blob fetch mode audit events, want none", n)
	}
	if rec := e.do(http.MethodPatch, path, "tok-reader", map[string]any{"settings": map[string]any{"blob_fetch_mode": "cache_first"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("reader update: status %d", rec.Code)
	}
}

// A Docker Hub mirror without a credential reports that one is recommended,
// and stops reporting it once one is attached.
func TestRegistries_DockerHubMirrorReportsCredentialState(t *testing.T) {
	e := newRegistryEnv(t)
	// Created through the store: the API refuses an upstream it cannot resolve
	// to a public address, which needs DNS.
	r, err := e.store.Create(t.Context(), registries.Registry{
		TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, Slug: "hubby",
		UpstreamURL: "https://registry-1.docker.io",
	})
	if err != nil {
		t.Fatal(err)
	}
	state := func() (bool, int) {
		rec := e.do(http.MethodGet, registriesPath+"/"+r.ID, "tok-reader", nil)
		var body struct {
			CredentialRecommended bool     `json:"credential_recommended"`
			Warnings              []string `json:"warnings"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("get = %d %s", rec.Code, rec.Body.String())
		}
		return body.CredentialRecommended, len(body.Warnings)
	}
	if recommended, warnings := state(); !recommended || warnings != 1 {
		t.Fatalf("anonymous Docker Hub mirror: credential_recommended = %v, warnings = %d", recommended, warnings)
	}

	cred, err := e.creds.Create(t.Context(), "t1", upstreamcred.New{
		Name: "hub", Scheme: "basic", Username: "u", Secret: "s", AllowedUpstreams: []string{"https://registry-1.docker.io"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"upstream_credential_id": cred.ID}); rec.Code != http.StatusOK {
		t.Fatalf("attach credential: %d %s", rec.Code, rec.Body.String())
	}
	if recommended, warnings := state(); recommended || warnings != 0 {
		t.Fatalf("after attaching a credential: credential_recommended = %v, warnings = %d", recommended, warnings)
	}
}

func countAction(actions []string, want string) int {
	n := 0
	for _, a := range actions {
		if a == want {
			n++
		}
	}
	return n
}
