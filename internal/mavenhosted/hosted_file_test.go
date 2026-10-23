package mavenhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

var _ api.HostedFileChecker = (*mavenhosted.Handler)(nil)

// fileRecord is the catalog row a deploy of body to path of reg records.
func fileRecord(reg registries.Registry, version, path string, body []byte) catalog.Record {
	_, _, sum256, _ := sums(body)
	return catalog.Record{
		Ecosystem:  "maven-published",
		Name:       groupID + ":" + artifact,
		Version:    version,
		Path:       path,
		StorageKey: mavenpackage.BlobKey(reg.ID, sum256),
	}
}

func requireServed(t *testing.T, checker api.HostedFileChecker, reg registries.Registry, rec catalog.Record, want bool) {
	t.Helper()
	got, err := checker.HostedFileServed(t.Context(), reg, rec)
	if err != nil || got != want {
		t.Fatalf("HostedFileServed(%s) = %v, %v; want %v", rec.Path, got, err, want)
	}
}

// The console download presigns a deployed file only when the registry serves
// it: a removed or staged version keeps its catalog rows and bytes, but is not
// served.
func TestHostedFileServed_RemovedAndStagedVersionsAreNotServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		deployRelease(t, router, "1.1.0")
		requireStatus(t, adminRequest(router, http.MethodDelete, adminPackages(e)+"/com.acme/billing/1.0.0", tokenAdmin), http.StatusNoContent)
		staged := filePath("2.0.0", "billing-2.0.0.jar")
		mustPut(t, router, staged, []byte("jar-2.0.0"))

		var checker api.HostedFileChecker = e.handler
		reg := registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Maven, Kind: registries.KindHosted}
		keptJar, keptPom := filePath("1.1.0", "billing-1.1.0.jar"), filePath("1.1.0", "billing-1.1.0.pom")

		requireServed(t, checker, reg, fileRecord(reg, "1.0.0", filePath("1.0.0", "billing-1.0.0.jar"), []byte("jar-1.0.0")), false)
		requireServed(t, checker, reg, fileRecord(reg, "1.0.0", filePath("1.0.0", "billing-1.0.0.pom"), []byte("<project>1.0.0</project>")), false)
		requireServed(t, checker, reg, fileRecord(reg, "1.1.0", keptJar, []byte("jar-1.1.0")), true)
		requireServed(t, checker, reg, fileRecord(reg, "1.1.0", keptPom, []byte("<project>1.1.0</project>")), true)
		requireServed(t, checker, reg, fileRecord(reg, "2.0.0", staged, []byte("jar-2.0.0")), false)

		// A row that names one file but points at another's bytes, a checksum
		// sidecar path, or coordinates that disagree with the path.
		requireServed(t, checker, reg, fileRecord(reg, "1.1.0", keptJar, []byte("<project>1.1.0</project>")), false)
		requireServed(t, checker, reg, fileRecord(reg, "1.1.0", keptJar+".sha1", []byte("jar-1.1.0")), false)
		requireServed(t, checker, reg, fileRecord(reg, "1.0.0", keptJar, []byte("jar-1.1.0")), false)
		other := fileRecord(reg, "1.1.0", keptJar, []byte("jar-1.1.0"))
		other.Name = "com.acme:other"
		requireServed(t, checker, reg, other, false)
	})
}

// A literal -SNAPSHOT file replaced after its version is ready must pass the
// registry's requirement as it is stored now, as a wire GET applies it.
func TestHostedFileServed_UnverifiedSnapshotReplacementIsNotServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.Provenance = &fakeIngester{}
		strict := e.newHosted("attested", map[string]any{"attestations": "require-valid"})
		router := e.router()
		base := "/maven/" + strict.Slug + "/"
		jar := snapDir + "billing-1.0-SNAPSHOT.jar"
		bundle := jar + ".sigstore.json"

		requireStatus(t, put(router, base+jar, tokenA, []byte("first")), http.StatusCreated)
		requireStatus(t, put(router, base+bundle, tokenA, []byte("{}")), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0-SNAPSHOT")), http.StatusCreated)

		var checker api.HostedFileChecker = e.handler
		requireServed(t, checker, strict, fileRecord(strict, "1.0-SNAPSHOT", jar, []byte("first")), true)

		requireStatus(t, put(router, base+jar, tokenB, []byte("replaced")), http.StatusCreated)
		requireServed(t, checker, strict, fileRecord(strict, "1.0-SNAPSHOT", jar, []byte("replaced")), false)
		requireServed(t, checker, strict, fileRecord(strict, "1.0-SNAPSHOT", jar, []byte("first")), false)
		requireServed(t, checker, strict, fileRecord(strict, "1.0-SNAPSHOT", bundle, []byte("{}")), true)
	})
}
