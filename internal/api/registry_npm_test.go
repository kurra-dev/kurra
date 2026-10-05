package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// recordingNpmAdmin is the admin side of NpmHosted: it records the calls and
// answers with err.
type recordingNpmAdmin struct {
	fakeHostedNpmPublish
	calls *[]string
	err   error
}

func (r recordingNpmAdmin) record(op string, reg registries.Registry, actor auth.Principal, name, version string) (NpmAdminResult, error) {
	*r.calls = append(*r.calls, op+" "+reg.TenantID+" "+reg.Slug+" "+actor.UserID+" "+name+"@"+version)
	return NpmAdminResult{Name: name, State: "removed", Versions: []string{version}}, r.err
}

func (r recordingNpmAdmin) AdminRemove(_ context.Context, reg registries.Registry, actor auth.Principal, name, version, _ string) (NpmAdminResult, error) {
	return r.record("remove", reg, actor, name, version)
}

func (r recordingNpmAdmin) AdminRestore(_ context.Context, reg registries.Registry, actor auth.Principal, name, version string) (NpmAdminResult, error) {
	return r.record("restore", reg, actor, name, version)
}

func (r recordingNpmAdmin) AdminPurge(_ context.Context, reg registries.Registry, actor auth.Principal, name, version string) (NpmAdminResult, error) {
	return r.record("purge", reg, actor, name, version)
}

func newNpmAdminEnv(t *testing.T, err error) (*registryEnv, *[]string) {
	t.Helper()
	calls := &[]string{}
	e := newRegistryEnv(t, func(d *Deps) { d.NpmHosted = recordingNpmAdmin{calls: calls, err: err} })
	return e, calls
}

func (e *registryEnv) hostedNpm(t *testing.T, slug string) registries.Registry {
	t.Helper()
	return e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": slug})
}

func TestNpmAdmin_Permissions(t *testing.T) {
	e, calls := newNpmAdminEnv(t, nil)
	r := e.hostedNpm(t, "main")
	base := registriesPath + "/" + r.ID + "/npm/"
	body := map[string]string{"name": "@acme/widget", "version": "1.0.0"}

	for _, tt := range []struct {
		action, token string
		want          int
	}{
		{"remove", "tok-publisher", http.StatusForbidden},
		{"remove", "tok-reader", http.StatusForbidden},
		{"remove", "tok-purge-only", http.StatusForbidden},     // registries:hard_delete alone does not remove
		{"remove", "tok-admin-t2", http.StatusForbidden},       // another tenant's admin
		{"remove", "tok-admin-no-purge", http.StatusForbidden}, // registries:admin alone does not remove
		{"remove", "tok-npm-publish", http.StatusForbidden},    // npm:publish does not imply npm:delete
		{"remove", "tok-npm-delete", http.StatusOK},
		{"remove", "tok-admin", http.StatusOK},
		{"restore", "tok-publisher", http.StatusForbidden},
		{"restore", "tok-purge-only", http.StatusForbidden},
		{"restore", "tok-npm-delete", http.StatusForbidden}, // restoring stays registries:admin
		{"restore", "tok-admin-no-purge", http.StatusOK},
		{"purge", "tok-publisher", http.StatusForbidden},
		{"purge", "tok-admin-no-purge", http.StatusForbidden}, // registries:admin alone does not purge
		{"purge", "tok-purge-only", http.StatusOK},
		{"purge", "tok-admin", http.StatusOK},
	} {
		if rec := e.do(http.MethodPost, base+tt.action, tt.token, body); rec.Code != tt.want {
			t.Errorf("%s as %s: status = %d, want %d (%s)", tt.action, tt.token, rec.Code, tt.want, rec.Body.String())
		}
	}
	want := []string{
		"remove t1 main u-tok-npm-delete @acme/widget@1.0.0",
		"remove t1 main u-admin @acme/widget@1.0.0",
		"restore t1 main u-tok-admin-no-purge @acme/widget@1.0.0",
		"purge t1 main u-tok-purge-only @acme/widget@1.0.0",
		"purge t1 main u-admin @acme/widget@1.0.0",
	}
	if len(*calls) != len(want) {
		t.Fatalf("calls = %v, want %v", *calls, want)
	}
	for i := range want {
		if (*calls)[i] != want[i] {
			t.Errorf("call %d = %q, want %q", i, (*calls)[i], want[i])
		}
	}
}

func TestNpmAdmin_RegistryChecks(t *testing.T) {
	e, calls := newNpmAdminEnv(t, nil)
	mirror := e.mustCreate(t, mirrorBody("npmjs"))
	hosted := e.hostedNpm(t, "main")
	pypi := e.mustCreate(t, map[string]any{"ecosystem": "pypi", "kind": "hosted", "slug": "main"})
	body := map[string]string{"name": "widget", "version": "1.0.0"}
	path := func(id, action string) string { return registriesPath + "/" + id + "/npm/" + action }

	if rec := e.do(http.MethodPost, path(mirror.ID, "remove"), "tok-admin", body); rec.Code != http.StatusConflict {
		t.Errorf("mirror: status = %d, want 409", rec.Code)
	}
	if rec := e.do(http.MethodPost, path(pypi.ID, "remove"), "tok-admin", body); rec.Code != http.StatusNotFound {
		t.Errorf("a registry of another ecosystem: status = %d, want 404", rec.Code)
	}
	if rec := e.do(http.MethodPost, path("nope", "remove"), "tok-admin", body); rec.Code != http.StatusNotFound {
		t.Errorf("unknown registry: status = %d, want 404", rec.Code)
	}
	// Another tenant's registry id under that tenant's own path is not found.
	if rec := e.do(http.MethodPost, "/api/v1/tenants/t2/registries/"+hosted.ID+"/npm/purge", "tok-admin-t2", body); rec.Code != http.StatusNotFound {
		t.Errorf("another tenant's registry: status = %d, want 404", rec.Code)
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused call reached the registry: %v", *calls)
	}

	// A removed registry has nothing to remove or restore, but its content
	// can still be purged.
	e.do(http.MethodDelete, registriesPath+"/"+hosted.ID, "tok-admin", nil)
	if rec := e.do(http.MethodPost, path(hosted.ID, "remove"), "tok-admin", body); rec.Code != http.StatusNotFound {
		t.Errorf("remove in a removed registry: status = %d, want 404", rec.Code)
	}
	if rec := e.do(http.MethodPost, path(hosted.ID, "purge"), "tok-admin", body); rec.Code != http.StatusOK {
		t.Errorf("purge in a removed registry: status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
}

func TestNpmAdmin_Validation(t *testing.T) {
	e, calls := newNpmAdminEnv(t, nil)
	r := e.hostedNpm(t, "main")
	path := func(action string) string { return registriesPath + "/" + r.ID + "/npm/" + action }

	for name, tc := range map[string]struct {
		action string
		body   any
		want   int
	}{
		"not json":                {"remove", "{", http.StatusBadRequest},
		"missing name":            {"remove", map[string]string{"version": "1.0.0"}, http.StatusUnprocessableEntity},
		"empty name":              {"purge", map[string]string{"name": ""}, http.StatusUnprocessableEntity},
		"restore without version": {"restore", map[string]string{"name": "widget"}, http.StatusUnprocessableEntity},
		"remove a package":        {"remove", map[string]string{"name": "widget"}, http.StatusOK},
		"purge a package":         {"purge", map[string]string{"name": "@acme/widget"}, http.StatusOK},
	} {
		if rec := e.do(http.MethodPost, path(tc.action), "tok-admin", tc.body); rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.want, rec.Body.String())
		}
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %v, want only the two valid ones", *calls)
	}
}

func TestNpmAdmin_ErrorMapping(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{npmpackage.ErrNotFound, http.StatusNotFound},
		{npmpackage.ErrNotRemoved, http.StatusConflict},
		{npmpackage.ErrPurged, http.StatusConflict},
		{npmpackage.ErrRetentionEnded, http.StatusConflict},
		{errors.New("disk on fire"), http.StatusInternalServerError},
	} {
		e, _ := newNpmAdminEnv(t, tt.err)
		r := e.hostedNpm(t, "main")
		rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/npm/restore", "tok-admin", map[string]string{"name": "widget", "version": "1.0.0"})
		if rec.Code != tt.want {
			t.Errorf("%v: status = %d, want %d (%s)", tt.err, rec.Code, tt.want, rec.Body.String())
		}
		if tt.want == http.StatusInternalServerError && decodeErr(t, rec).Error.Message != "internal error" {
			t.Errorf("an internal error leaked its cause: %s", rec.Body.String())
		}
	}
}
