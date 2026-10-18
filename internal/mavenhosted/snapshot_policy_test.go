package mavenhosted_test

import (
	"net/http"
	"testing"
)

// A ready snapshot's literal -SNAPSHOT files stay writable, and a replacement
// or a new one is completed without the promotion check, so a registry that
// requires verified provenance must not serve one whose bundle no longer
// verifies the bytes stored.
func TestSnapshot_RequireValid_AppliesToFilesWrittenAfterTheVersionIsReady(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.Provenance = &fakeIngester{}
		strict := e.newHosted("attested", map[string]any{"attestations": "require-valid"})
		router := e.router()
		base := "/maven/" + strict.Slug + "/"
		jar := snapDir + "billing-1.0-SNAPSHOT.jar"

		requireStatus(t, put(router, base+jar, tokenA, []byte("first")), http.StatusCreated)
		requireStatus(t, put(router, base+jar+".sigstore.json", tokenA, []byte("{}")), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0-SNAPSHOT")), http.StatusCreated)
		requireStatus(t, get(router, base+jar), http.StatusOK)

		// Another publisher replaces the jar and leaves the old bundle.
		requireStatus(t, put(router, base+jar, tokenB, []byte("replaced")), http.StatusCreated)
		if rec := get(router, base+jar); rec.Code == http.StatusOK {
			t.Fatalf("served %q, whose bundle was verified against other bytes", rec.Body.String())
		}

		// A new file with no bundle at all.
		extra := snapDir + "billing-1.0-SNAPSHOT-extra.jar"
		requireStatus(t, put(router, base+extra, tokenB, []byte("unsigned")), http.StatusCreated)
		if rec := get(router, base+extra); rec.Code == http.StatusOK {
			t.Fatalf("served an unattested file of a require-valid registry: %q", rec.Body.String())
		}
	})
}
