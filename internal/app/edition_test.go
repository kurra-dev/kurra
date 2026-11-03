package app

import "testing"

// The open-source edition allows a Docker Hub mirror without a credential.
func TestOSS_AllowsAnAnonymousDockerHubMirror(t *testing.T) {
	if OSS().RequireDockerHubCredential() {
		t.Fatal("the open-source edition requires a Docker Hub credential")
	}
}
