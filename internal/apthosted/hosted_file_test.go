package apthosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apthosted"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/catalog"
)

var _ api.HostedFileChecker = (*apthosted.Handler)(nil)

// The console download presigns a package file only when the registry serves
// it: a removed package keeps its catalog row and its bytes, but is not
// served.
func TestHostedFileServed(t *testing.T) {
	e := newEnv(t)
	gone, kept, epoch := hello("1.0"), deb{name: "keep", version: "1.0", arch: "amd64"}, deb{name: "epoch", version: "2:3.1-1", arch: "all"}
	for _, d := range []deb{gone, kept, epoch} {
		e.publish(t, e.hosted, "stable", d)
	}
	digest := map[string]string{
		"gone":  sha256Hex(gone.bytes()),
		"kept":  sha256Hex(kept.bytes()),
		"epoch": sha256Hex(epoch.bytes()),
	}
	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	requireStatus(t, e.getMember(helloPool), http.StatusNotFound)

	reg := e.hosted
	record := func(d deb, path, version, key string) catalog.Record {
		return catalog.Record{Ecosystem: "apt-published", Name: d.name, Version: version, Path: path, StorageKey: key}
	}
	for _, tc := range []struct {
		label string
		rec   catalog.Record
		want  bool
	}{
		{"kept", record(kept, "apt", "1.0/amd64", aptpackage.PoolKey(reg.ID, digest["kept"])), true},
		{"kept with an epoch", record(epoch, "apt", "2:3.1-1/all", aptpackage.PoolKey(reg.ID, digest["epoch"])), true},
		{"removed", record(gone, "apt", "1.0/amd64", aptpackage.PoolKey(reg.ID, digest["gone"])), false},
		{"never published", record(kept, "apt", "9.9/amd64", aptpackage.PoolKey(reg.ID, digest["kept"])), false},
		{"other architecture", record(kept, "apt", "1.0/arm64", aptpackage.PoolKey(reg.ID, digest["kept"])), false},
		{"epoch dropped", record(epoch, "apt", "3.1-1/all", aptpackage.PoolKey(reg.ID, digest["epoch"])), false},
		{"another package's key", record(kept, "apt", "1.0/amd64", aptpackage.PoolKey(reg.ID, digest["gone"])), false},
		{"another registry's key", record(kept, "apt", "1.0/amd64", aptpackage.PoolKey(e.signed.ID, digest["kept"])), false},
		{"other file kind", record(kept, "pool", "1.0/amd64", aptpackage.PoolKey(reg.ID, digest["kept"])), false},
		{"no architecture", record(kept, "apt", "1.0", aptpackage.PoolKey(reg.ID, digest["kept"])), false},
	} {
		got, err := e.handler.HostedFileServed(t.Context(), reg, tc.rec)
		if err != nil || got != tc.want {
			t.Errorf("%s: HostedFileServed = %v, %v; want %v", tc.label, got, err, tc.want)
		}
	}
}
