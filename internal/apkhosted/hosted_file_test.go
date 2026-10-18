package apkhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkhosted"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*apkhosted.Handler)(nil)

// The console download presigns a package file only when the registry serves
// it: a removed package, or one whose index is not yet signed, keeps its
// catalog row and its bytes, but is not served.
func TestHostedFileServed(t *testing.T) {
	e := newEnv(t)
	gone := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	kept := pkg{name: "keep", version: "1.0-r0", arch: "x86_64"}
	anywhere := pkg{name: "docs", version: "2.1-r3", arch: "noarch"}
	for _, p := range []pkg{gone, kept, anywhere} {
		e.publish(t, e.hosted, p)
	}
	rec := e.admin(http.MethodPost, e.adminPath(e.hosted, "/apk-packages/remove"), tokenAdmin, []byte(`{"name":"hello","version":"1.0-r0"}`))
	requireStatus(t, rec, http.StatusOK)
	requireStatus(t, e.get(e.hosted, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember), http.StatusNotFound)
	requireStatus(t, e.get(e.hosted, branch+"/main/x86_64/keep-1.0-r0.apk", tokenMember), http.StatusOK)

	s := newSigner(t)
	e.register(t, e.signed, s)
	staged := s.pkg("staged", "1.0-r0")
	e.publish(t, e.signed, staged)
	requireStatus(t, e.get(e.signed, branch+"/main/x86_64/staged-1.0-r0.apk", tokenMember), http.StatusNotFound)

	record := func(p pkg, version, path, key string) catalog.Record {
		return catalog.Record{Ecosystem: "apk-published", Name: p.name, Version: version, Path: path, StorageKey: key}
	}
	key := func(reg registries.Registry, p pkg) string { return apkpackage.PoolKey(reg.ID, sha256Hex(p.bytes())) }
	check := func(label string, reg registries.Registry, rec catalog.Record, want bool) {
		t.Helper()
		got, err := e.handler.HostedFileServed(t.Context(), reg, rec)
		if err != nil || got != want {
			t.Errorf("%s: HostedFileServed = %v, %v; want %v", label, got, err, want)
		}
	}

	check("kept", e.hosted, record(kept, "1.0-r0/x86_64", "apk", key(e.hosted, kept)), true)
	check("kept noarch", e.hosted, record(anywhere, "2.1-r3/noarch", "apk", key(e.hosted, anywhere)), true)
	check("removed", e.hosted, record(gone, "1.0-r0/x86_64", "apk", key(e.hosted, gone)), false)
	check("never published", e.hosted, record(kept, "9.9-r0/x86_64", "apk", key(e.hosted, kept)), false)
	check("other architecture", e.hosted, record(kept, "1.0-r0/aarch64", "apk", key(e.hosted, kept)), false)
	check("another package's key", e.hosted, record(kept, "1.0-r0/x86_64", "apk", key(e.hosted, gone)), false)
	check("another registry's key", e.hosted, record(kept, "1.0-r0/x86_64", "apk", key(e.signed, kept)), false)
	check("other file kind", e.hosted, record(kept, "1.0-r0/x86_64", "index", key(e.hosted, kept)), false)
	check("no architecture", e.hosted, record(kept, "1.0-r0", "apk", key(e.hosted, kept)), false)
	check("awaiting a signed index", e.signed, record(staged, "1.0-r0/x86_64", "apk", key(e.signed, staged)), false)

	revision, content := e.pending(t, e.signed, "x86_64")
	requireStatus(t, e.putSignature(e.signed, "x86_64", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)), http.StatusOK)
	requireStatus(t, e.get(e.signed, branch+"/main/x86_64/staged-1.0-r0.apk", tokenMember), http.StatusOK)
	check("signed index", e.signed, record(staged, "1.0-r0/x86_64", "apk", key(e.signed, staged)), true)
}
