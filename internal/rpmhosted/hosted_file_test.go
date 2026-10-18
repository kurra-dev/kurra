package rpmhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/rpmhosted"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

var _ api.HostedFileChecker = (*rpmhosted.Handler)(nil)

// The console download presigns a package file only when the registry serves
// it: a removed package keeps its catalog row and its bytes, but is not
// served.
func TestHostedFileServed(t *testing.T) {
	e := newEnv(t)
	gone, kept := testRPM(t), headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")
	e.mustUpload(t, e.hosted, gone)
	e.mustUpload(t, e.hosted, kept)
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.requireGone(t, hostedSlug, kurraTestFile)
	e.requireServed(t, hostedSlug, supFile)

	reg := e.hosted
	goneKey, keptKey := rpmpackage.BlobKey(reg.ID, sha256Hex(gone)), rpmpackage.BlobKey(reg.ID, sha256Hex(kept))
	record := func(name, version, path, key string) catalog.Record {
		return catalog.Record{Ecosystem: "rpm-published", Name: name, Version: version, Path: path, StorageKey: key}
	}
	for _, tc := range []struct {
		label string
		rec   catalog.Record
		want  bool
	}{
		{"kept", record("vfy-sup", "1.0-1.noarch", "rpm", keptKey), true},
		{"removed", record("kurra-test", "1.0.0-1.noarch", "rpm", goneKey), false},
		{"never published", record("vfy-sup", "9.9-1.noarch", "rpm", keptKey), false},
		{"other architecture", record("vfy-sup", "1.0-1.x86_64", "rpm", keptKey), false},
		{"another package's key", record("vfy-sup", "1.0-1.noarch", "rpm", goneKey), false},
		{"another registry's key", record("vfy-sup", "1.0-1.noarch", "rpm", rpmpackage.BlobKey(e.signed.ID, sha256Hex(kept))), false},
		{"other file kind", record("vfy-sup", "1.0-1.noarch", "repodata", keptKey), false},
		{"malformed version", record("vfy-sup", "1.0", "rpm", keptKey), false},
		{"no version", record("vfy-sup", "", "rpm", keptKey), false},
	} {
		got, err := e.handler.HostedFileServed(t.Context(), reg, tc.rec)
		if err != nil || got != tc.want {
			t.Errorf("%s: HostedFileServed = %v, %v; want %v", tc.label, got, err, tc.want)
		}
	}
}
