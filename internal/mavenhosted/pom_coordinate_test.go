package mavenhosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// A POM states the coordinate its bytes belong to; kurra refuses one whose
// project-level groupId/artifactId/version does not match the path it is
// deployed under, so an attested artifact cannot be re-published under another
// coordinate (a different groupId relabel). A parent-inherited (empty) field is
// tolerated. Regression guard for the 2026-10-19 security audit Finding 6
// (review residual R1a).
func TestPutPOM_CoordinateMustMatchThePath(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		hosted := e.newHosted("hosted", nil)
		router := e.router()
		base := "/maven/" + hosted.Slug + "/"

		// The path is com/acme/billing/<version>/... (groupID com.acme). A POM
		// declaring a different groupId is refused: this is what stops
		// com.acme's attested bytes being served under another coordinate.
		mismatch := put(router, base+filePath("1.0.0", "billing-1.0.0.pom"), tokenA,
			[]byte(`<project><groupId>com.evil</groupId><artifactId>billing</artifactId><version>1.0.0</version></project>`))
		requireStatus(t, mismatch, http.StatusBadRequest)
		if !strings.Contains(mismatch.Body.String(), "but its path is") {
			t.Errorf("body = %q, want a coordinate-mismatch refusal", mismatch.Body.String())
		}

		// A POM whose coordinate matches the path is accepted.
		ok := put(router, base+filePath("1.0.1", "billing-1.0.1.pom"), tokenA,
			[]byte(`<project><groupId>com.acme</groupId><artifactId>billing</artifactId><version>1.0.1</version></project>`))
		requireStatus(t, ok, http.StatusCreated)

		// A parent-inherited POM that omits the project-level groupId/version is
		// accepted (the empty fields are tolerated).
		inherited := put(router, base+filePath("1.0.2", "billing-1.0.2.pom"), tokenA,
			[]byte(`<project><parent><groupId>com.acme</groupId><version>1.0.2</version></parent><artifactId>billing</artifactId></project>`))
		requireStatus(t, inherited, http.StatusCreated)

		// A wrong artifactId is refused too.
		wrongArtifact := put(router, base+filePath("1.0.3", "billing-1.0.3.pom"), tokenA,
			[]byte(`<project><groupId>com.acme</groupId><artifactId>other</artifactId><version>1.0.3</version></project>`))
		requireStatus(t, wrongArtifact, http.StatusBadRequest)
	})
}
