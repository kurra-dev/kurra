package mavenhosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// fileCount is how many files the store holds, of any state.
func (f *fakeStore) fileCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, pkg := range f.pkgs {
		for _, v := range pkg.versions {
			n += len(v.files)
		}
	}
	return n
}

// A hosted Maven registry asks governance once per deployed content file and
// honours the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov
	router := e.router()

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Maven,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.fake.fileCount,
		// The deferred write audit records a 503 as a conflict.
		UnavailableOutcome: hosted.OutcomeConflict,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			path := filePath(version, artifact+"-"+version+".jar")
			jar := []byte("jar-" + version)
			sum := sha256.Sum256(jar)
			return hostedparity.PublishResult{
				Rec: put(router, hostedURL+"/"+path, tokenA, jar),
				Want: hostedparity.PublishWant{
					Name: groupID + ":" + artifact, Version: version, Size: int64(len(jar)), File: path, Digest: hex.EncodeToString(sum[:]),
					// Every file is reported as a change, not as a publish.
					NoPublishEvent: true,
				},
			}
		},
	})
}

// Only content files are decided: a checksum, a signature and the metadata
// document are not.
func TestHostedPublishReview_OnlyContentFiles(t *testing.T) {
	e := newEnv(t)
	gov := hostedparity.NewRecordingGovernance(nil)
	e.handler.Governance = gov
	router := e.router()
	pom := filePath("1.0.0", artifact+"-1.0.0.pom")
	mustPut(t, router, pom, []byte("<project>1.0.0</project>"))
	put(router, hostedURL+"/"+pom+".sha1", tokenA, []byte("aaaa"))
	put(router, hostedURL+"/"+pom+".asc", tokenA, []byte("sig"))
	mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
	if n := len(gov.Requests()); n != 1 {
		t.Fatalf("Decide calls = %d, want 1 (the pom only)", n)
	}
}
