package apkhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fakeBlocklist blocks every version of one package name.
type fakeBlocklist struct{ name string }

func (f fakeBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Name == f.name {
		return policy.Verdict{Decision: policy.Block}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// HostedBlocks answers for the whole ecosystem, as the enterprise blocklist
// does.
func (f fakeBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return f, nil
}

func (f fakeBlocklist) Blocked(name, _ string) (policy.Verdict, bool) {
	if name == f.name {
		return policy.Verdict{Decision: policy.Block}, true
	}
	return policy.Verdict{}, false
}

func (f fakeBlocklist) Fingerprint() string { return f.name }

// A package blocked after it was listed is refused from then on and left out
// of the next snapshot's index, so apk never selects it; the other packages
// stay listed and served. Unblocking lists it again.
func TestServe_ABlockedPackageIsRefusedAndLeftOutOfTheIndex(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "hello", version: "1.0-r0", arch: "x86_64"})
	e.publish(t, e.hosted, pkg{name: "keep", version: "1.0-r0", arch: "x86_64"})
	both := []string{"hello-1.0-r0", "keep-1.0-r0"}
	if names := e.indexNames(t, e.hosted, "x86_64"); !slices.Equal(names, both) {
		t.Fatalf("index before the block = %v", names)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "hello"}
	requireStatus(t, e.get(e.hosted, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember), http.StatusUnavailableForLegalReasons)
	requireStatus(t, e.get(e.hosted, branch+"/main/x86_64/keep-1.0-r0.apk", tokenMember), http.StatusOK)
	if names := e.indexNames(t, e.hosted, "x86_64"); !slices.Equal(names, []string{"keep-1.0-r0"}) {
		t.Fatalf("index after the block = %v", names)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "nothing"}
	if names := e.indexNames(t, e.hosted, "x86_64"); !slices.Equal(names, both) {
		t.Fatalf("index after unblocking = %v", names)
	}
	requireStatus(t, e.get(e.hosted, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember), http.StatusOK)
}

func TestRemovalRestorePurge(t *testing.T) {
	e := newEnv(t)
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	e.publish(t, e.hosted, p)
	e.publish(t, e.hosted, pkg{name: "keep", version: "1.0-r0", arch: "x86_64"})
	call := func(action, token string) (int, string) {
		body := `{"name":"hello","version":"1.0-r0"}`
		rec := e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/"+action), token, []byte(body))
		return rec.Code, rec.Body.String()
	}

	// Publishers cannot remove; apk:delete can.
	if code, _ := call("remove", tokenMember); code != http.StatusForbidden {
		t.Fatalf("publisher remove: %d", code)
	}
	code, body := call("remove", tokenDeleter)
	if code != http.StatusOK {
		t.Fatalf("remove: %d %s", code, body)
	}
	// Restoring stays registries:admin.
	if code, _ := call("restore", tokenDeleter); code != http.StatusForbidden {
		t.Fatalf("restore with %s: %d", rbac.PermissionApkDelete, code)
	}
	var res struct {
		Packages []struct{ Name, State, Filename string }
	}
	if err := json.Unmarshal([]byte(body), &res); err != nil || len(res.Packages) != 1 || res.Packages[0].State != "removed" || res.Packages[0].Filename != "hello-1.0-r0.apk" {
		t.Fatalf("remove result = %s", body)
	}

	// Gone from the index and from download at once; the rest stays.
	if names := e.indexNames(t, e.hosted, "x86_64"); !slices.Equal(names, []string{"keep-1.0-r0"}) {
		t.Fatalf("index after removal = %v", names)
	}
	if rec := e.get(e.hosted, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("download after removal: %d", rec.Code)
	}
	// A removed version is never published again.
	rec := e.upload(t, e.hosted, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch})
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "cannot be published again") && !strings.Contains(rec.Body.String(), "cannot publish over") {
		t.Fatalf("re-upload body = %s", rec.Body.String())
	}

	// Restore brings it back.
	if code, body := call("restore", tokenAdmin); code != http.StatusOK {
		t.Fatalf("restore: %d %s", code, body)
	}
	if names := e.indexNames(t, e.hosted, "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0", "keep-1.0-r0"}) {
		t.Fatalf("index after restore = %v", names)
	}
	requireStatus(t, e.get(e.hosted, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember), http.StatusOK)

	// A package that is published cannot be purged or restored.
	if code, _ := call("purge", tokenAdmin); code != http.StatusConflict {
		t.Fatalf("purge of a published package: %d", code)
	}
	if code, _ := call("restore", tokenAdmin); code != http.StatusConflict {
		t.Fatalf("restore of a published package: %d", code)
	}

	// Purge deletes the file for good.
	if code, _ := call("remove", tokenAdmin); code != http.StatusOK {
		t.Fatal("remove again")
	}
	if code, body := call("purge", tokenAdmin); code != http.StatusOK || !strings.Contains(body, `"purged"`) {
		t.Fatalf("purge: %d %s", code, body)
	}
	if code, _ := call("restore", tokenAdmin); code != http.StatusConflict {
		t.Fatalf("restore of a purged package: %d", code)
	}
	if code, _ := call("remove", tokenAdmin); code != http.StatusNotFound {
		t.Fatalf("remove of a purged package: %d", code)
	}
}

func TestRemovalValidationAndTenantScope(t *testing.T) {
	e := newEnv(t)
	for _, body := range []string{`{`, `{"name":"Bad Name","version":"1.0-r0"}`, `{"name":"hello"}`, `{"name":"hello","version":"not a version"}`} {
		code := e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/remove"), tokenAdmin, []byte(body)).Code
		if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("%q: %d", body, code)
		}
	}
	if code := e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/remove"), tokenAdmin, []byte(`{"name":"ghost","version":"1.0-r0"}`)).Code; code != http.StatusNotFound {
		t.Errorf("unknown package: %d", code)
	}
	if code := e.admin(http.MethodPost, e.adminPath(e.mirror, "/apk-packages/remove"), tokenAdmin, []byte(`{"name":"ghost","version":"1.0-r0"}`)).Code; code != http.StatusConflict {
		t.Errorf("mirror: %d", code)
	}
}

func TestEmptyRepositoryAfterRemovalStillHasAValidIndex(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "only", version: "1.0-r0", arch: "x86_64"})
	requireStatus(t, e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/remove"), tokenAdmin, []byte(`{"name":"only","version":"1.0-r0"}`)), http.StatusOK)

	served := e.readIndex(t, e.hosted, "x86_64")
	idx, err := apkfile.ParseIndex(strings.NewReader(string(served)))
	if err != nil {
		t.Fatalf("the index of an emptied repository does not parse: %v", err)
	}
	if len(idx.Entries) != 0 {
		t.Fatalf("entries = %+v", idx.Entries)
	}
}

func TestRemovalOnSignedRegistryKeepsServingUntilSigned(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.register(t, e.signed, s)
	e.publish(t, e.signed, s.pkg("hello", "1.0-r0"))
	revision, content := e.pending(t, e.signed, "x86_64")
	requireStatus(t, e.putSignature(e.signed, "x86_64", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)), http.StatusOK)

	rec := e.admin(http.MethodPost, e.adminPath(e.signed, "/apk-packages/remove"), tokenAdmin, []byte(`{"name":"hello","version":"1.0-r0"}`))
	requireStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "warnings") {
		t.Fatalf("no warning about the signed index: %s", rec.Body.String())
	}
	// The signed index still lists it; the file is gone.
	if names := e.indexNames(t, e.signed, "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0"}) {
		t.Fatalf("signed index = %v", names)
	}
	if rec := e.get(e.signed, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("download: %d", rec.Code)
	}
	// The pending index is the empty one; signing it publishes the removal.
	revision, content = e.pending(t, e.signed, "x86_64")
	requireStatus(t, e.putSignature(e.signed, "x86_64", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)), http.StatusOK)
	if names := e.indexNames(t, e.signed, "x86_64"); len(names) != 0 {
		t.Fatalf("index after signing the removal = %v", names)
	}
}
