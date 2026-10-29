package ociwire_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// digestOfSeeded is the digest seedReferrers gives the i-th referrer.
func digestOfSeeded(registryID string, i int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", registryID, i)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// A subject with more referrers than a page answers in pages linked by
// Link rel="next", as the distribution spec allows: every referrer once, in
// push order, the artifactType filter kept on every page, and no Link on the
// last page.
func TestReferrersPagesWithLink(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.Docker, "paging", nil)
	const n = 2*ociregistry.ReferrersPage + 7
	subject := seedReferrers(t, f, reg, n)
	eng, err := ociregistry.New(ociregistry.Config{
		TenantID: reg.TenantID, RegistryID: reg.ID,
		Meta: ocipg.New(f.DB), Blobs: ociregistry.NewBlobStore(memstore.New()),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := ociwire.NewHandler(ociwire.Options{Engine: func(*http.Request) (*ociregistry.Engine, error) { return eng, nil }})

	walk := func(first string) (digests []string, sizes []int) {
		t.Helper()
		for target := first; target != ""; {
			status, header, body := hostedbench.Get(h, target, nil)
			if status != http.StatusOK {
				t.Fatalf("GET %s = %d: %s", target, status, body)
			}
			if strings.Contains(first, "artifactType=") && header.Get("OCI-Filters-Applied") != "artifactType" {
				t.Fatalf("GET %s: no OCI-Filters-Applied", target)
			}
			var ix struct {
				Manifests []ociregistry.Descriptor `json:"manifests"`
			}
			if err := json.Unmarshal(body, &ix); err != nil {
				t.Fatal(err)
			}
			sizes = append(sizes, len(ix.Manifests))
			for _, m := range ix.Manifests {
				digests = append(digests, m.Digest)
			}
			target = nextLink(header.Get("Link"))
			if target != "" && !strings.HasPrefix(target, "/v2/app/referrers/"+subject+"?") {
				t.Fatalf("Link target %q", target)
			}
			if len(sizes) > 10 {
				t.Fatal("the pages do not end")
			}
		}
		return digests, sizes
	}

	all, sizes := walk("/v2/app/referrers/" + subject)
	if fmt.Sprint(sizes) != fmt.Sprint([]int{ociregistry.ReferrersPage, ociregistry.ReferrersPage, 7}) {
		t.Fatalf("page sizes %v", sizes)
	}
	seen := map[string]bool{}
	for _, d := range all {
		if seen[d] {
			t.Fatalf("%s listed twice", d)
		}
		seen[d] = true
	}
	// Seeded one second apart: referrer i is the i-th in push order.
	if want := digestOfSeeded(reg.ID, 1); all[0] != want {
		t.Fatalf("first referrer %s, want %s", all[0], want)
	}
	if want := digestOfSeeded(reg.ID, n); all[len(all)-1] != want {
		t.Fatalf("last referrer %s, want %s", all[len(all)-1], want)
	}

	sboms, sizes := walk("/v2/app/referrers/" + subject + "?artifactType=application/vnd.example.sbom")
	if len(sboms) != n/2 || len(sizes) != 2 {
		t.Fatalf("filtered: %d referrers in pages %v, want %d in 2", len(sboms), sizes, n/2)
	}

	status, _, body := hostedbench.Get(h, "/v2/app/referrers/"+subject+"?last=garbage", nil)
	if status != http.StatusBadRequest || !strings.Contains(string(body), ociregistry.CodePaginationInvalid) {
		t.Fatalf("a malformed page token = %d: %s", status, body)
	}
}
