package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// Every check that refuses a download says so in the same words and in the
// body shape the client prints, with the status the check already used.
func TestHandleFetchError_EveryRefusalCarriesAMessage(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"}
	cases := []struct {
		name       string
		err        error
		status     int
		wantInBody []string
		retryAfter bool
	}{
		{
			"signature policy",
			&cache.ErrSignatureBlocked{Artifact: art, Verdict: cache.SignatureVerdict{Blocked: true, Reason: "the registry signature for this version is not verified"}},
			http.StatusUnavailableForLegalReasons,
			[]string{"left-pad 1.3.0", "kurra's registry signature policy", "not verified", "Ask an administrator"}, false,
		},
		{
			"attestation policy",
			&cache.ErrAttestationBlocked{Artifact: art, Verdict: cache.SignatureVerdict{Blocked: true, Reason: "no build attestation"}},
			http.StatusUnavailableForLegalReasons,
			[]string{"left-pad 1.3.0", "kurra's build attestation policy", "no build attestation"}, false,
		},
		{
			"refused on another replica",
			&cache.ErrRefusedByPeer{Artifact: art, Kind: cache.RefusalPolicy, Reason: "flagged"},
			http.StatusUnavailableForLegalReasons,
			[]string{"left-pad 1.3.0", "blocked by kurra policy: flagged"}, false,
		},
		{
			"name reputation",
			&cache.ErrReputationBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{`one edit from popular package "left-pad"`}}},
			http.StatusForbidden,
			[]string{"left-pad 1.3.0", "kurra's name reputation check", "one edit from popular package"}, false,
		},
		{
			"ecosystem disabled",
			&cache.ErrEcosystemDisabled{Ecosystem: "npm"},
			http.StatusForbidden,
			[]string{"the npm ecosystem is disabled for this tenant", "Ask an administrator to enable it"}, false,
		},
		{
			"integrity mismatch",
			cache.ErrIntegrity,
			http.StatusBadGateway,
			[]string{"left-pad 1.3.0", "failed kurra's integrity check", "nothing was cached"}, false,
		},
		{
			"definitive checksum database mismatch",
			&cache.ErrContentMismatch{Artifact: art, Scheme: registry.SchemeChecksumDatabase, Reason: "the file's hash does not match the Go checksum database"},
			http.StatusBadGateway,
			[]string{"left-pad 1.3.0", "failed kurra's integrity check", "does not match the Go checksum database", "nothing was cached"}, false,
		},
		{
			"governance check unavailable",
			&cache.ErrBlocklistUnavailable{Artifact: art},
			http.StatusServiceUnavailable,
			[]string{"could not check policy for left-pad 1.3.0", "Retry shortly"}, true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
			c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
			if handleFetchError(c, Deps{}, art, tc.err) {
				t.Fatal("a refusal must stop the request")
			}
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if (rec.Header().Get("Retry-After") != "") != tc.retryAfter {
				t.Fatalf("Retry-After = %q, want set: %v", rec.Header().Get("Retry-After"), tc.retryAfter)
			}
			// npm prints the "error" field, so that is where the message must be.
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q is not the JSON npm reads: %v", rec.Body.String(), err)
			}
			for _, want := range tc.wantInBody {
				if !strings.Contains(body.Error, want) {
					t.Errorf("message %q does not say %q", body.Error, want)
				}
			}
			if !strings.HasPrefix(body.Error, "Access is denied:") && tc.name != "governance check unavailable" {
				t.Errorf("message %q does not start the way every refusal does", body.Error)
			}
		})
	}
}

// The same refusal reaches each client in the shape that client reads, whatever
// the status.
func TestWriteRefusal_StatusAndShape(t *testing.T) {
	const msg = "Access is denied: x 1.0 is blocked by kurra policy: r. Ask an administrator to review this decision."
	for _, tc := range []struct {
		ecosystem, contentType, contains string
	}{
		{"docker", "application/json; charset=utf-8", `"errors"`},
		{"composer", "application/json", `"warning"`},
		{"maven", "application/problem+json", `"status":403`},
		{"pypi", "application/problem+json", `"detail"`},
		{"cargo", "text/plain; charset=utf-8", "Access is denied"},
	} {
		t.Run(tc.ecosystem, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
			writeRefusal(c, registry.Artifact{Ecosystem: tc.ecosystem}, http.StatusForbidden, msg)
			if rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != tc.contentType || !strings.Contains(rec.Body.String(), tc.contains) {
				t.Fatalf("%d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
			if !c.IsAborted() {
				t.Fatal("a refusal ends the request")
			}
		})
	}
}

// A tenant that switched an ecosystem off gets the message, not a bare 403,
// on the routes that check it before any fetch.
func TestCheckEcosystemEnabled_RefusalCarriesTheMessage(t *testing.T) {
	gw := cache.New(registry.NewManager(), storagetest.Shared{Store: memstore.New()})
	gw.Settings = disabledSettings{"npm"}
	deps := Deps{Gateway: gw}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	if checkEcosystemEnabled(c, deps, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm"}) {
		t.Fatal("a disabled ecosystem must be refused")
	}
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "the npm ecosystem is disabled for this tenant") {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if checkEcosystemEnabled(c, deps, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "pypi"}) == false {
		t.Fatal("another ecosystem stays enabled")
	}
}

type disabledSettings []string

func (d disabledSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	list := make([]any, len(d))
	for i, e := range d {
		list[i] = e
	}
	return map[string]any{"disabled_ecosystems": list}, nil
}

func TestReputationBlocked_CarriesTheMessageWithItsStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	writeReputationBlocked(c, registry.Artifact{Ecosystem: "pypi", Name: "reqeusts"}, []string{`one edit from popular package "requests"`})
	if rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != "application/problem+json" ||
		!strings.Contains(rec.Body.String(), "reqeusts is blocked by kurra's name reputation check") {
		t.Fatalf("%d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestReservedMessage(t *testing.T) {
	if got, want := reservedNameMessage("gem", "rake"), `Access is denied: gem "rake" is reserved by a hosted registry and is not served by mirror registries. Use the hosted registry for this name.`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
