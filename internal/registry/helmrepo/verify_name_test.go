package helmrepo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// A provenance file vouches for the chart file it names. An index entry for
// nginx 9.9.9 whose URL is the signed nginx-1.2.0.tgz must not make the old
// release verify as 9.9.9: Helm's own --verify looks the downloaded file's
// name up in the provenance file and refuses it.
func TestVerifyContent_AnotherVersionsSignedFileDoesNotVerify(t *testing.T) {
	signer := newSigner(t)
	prov := provenance(t, signer, "nginx-1.2.0.tgz", hexSHA256(chartBytes))
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			_, _ = fmt.Fprint(w, "apiVersion: v1\nentries:\n  nginx:\n  - name: nginx\n    version: 9.9.9\n    urls:\n    - charts/nginx-1.2.0.tgz\n")
		case "/charts/nginx-1.2.0.tgz":
			_, _ = w.Write(chartBytes)
		case "/charts/nginx-1.2.0.tgz.prov":
			_, _ = w.Write(prov)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL, srv.Client())
	a.Keys = registered(t, signer)

	got := a.VerifyContent(context.Background(), registry.Artifact{Ecosystem: "helm", Name: "nginx", Version: "9.9.9", Path: "nginx-9.9.9.tgz"}, chartFile(t, chartBytes))

	if got.State == registry.VerificationVerified {
		t.Fatalf("nginx 1.2.0's signed file verified as nginx 9.9.9: %+v", got)
	}
}
