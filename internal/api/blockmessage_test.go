package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

type advisoryEntries map[string]string

type stubAdvisoryStore struct {
	advisory.Store
	rows advisoryEntries
}

func (s stubAdvisoryStore) Get(_ context.Context, _, name, version string) (advisory.Entry, bool, error) {
	raw, ok := s.rows[name+"@"+version]
	return advisory.Entry{Advisories: json.RawMessage(raw)}, ok, nil
}

type stubOSVStore struct {
	osv.Store
	records []osv.AffectedRecord
}

func (s stubOSVStore) FindAffecting(context.Context, string, string) ([]osv.AffectedRecord, error) {
	return s.records, nil
}

func npmDeps(rows advisoryEntries) *Deps {
	return &Deps{Advisory: &advisory.Resolver{Store: stubAdvisoryStore{rows: rows}}}
}

const lodashAdvisory = `[{"id":1106913,"url":"https://github.com/advisories/GHSA-35jh-r3h4-6jhm","title":"Command Injection in lodash","severity":"critical","patched_versions":">=4.17.21"}]`

func TestBlockedMessage_NPMAdvisory(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "lodash", Path: "lodash-4.17.20.tgz"}
	deps := npmDeps(advisoryEntries{"lodash@4.17.20": lodashAdvisory})
	verdict := policy.Verdict{Decision: policy.Block, Reasons: []string{"Command Injection in lodash"}, References: []string{"1106913"}}

	got := blockedMessage(context.Background(), deps, art, verdict)
	want := "Access is denied: lodash 4.17.20 is blocked by kurra policy because of advisory GHSA-35jh-r3h4-6jhm (critical). " +
		"Use 4.17.21 or later, or ask an administrator to review this decision."
	if got != want {
		t.Fatalf("message =\n%q\nwant\n%q", got, want)
	}
}

func TestBlockedMessage_ManyAdvisoriesDisagreeingOnFix(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "pkg", Version: "1.0.0"}
	deps := npmDeps(advisoryEntries{"pkg@1.0.0": `[
		{"id":1,"url":"https://github.com/advisories/GHSA-aaaa-bbbb-cccc","severity":"high","patched_versions":">=1.0.1"},
		{"id":2,"url":"https://github.com/advisories/GHSA-dddd-eeee-ffff","severity":"critical","patched_versions":">=1.2.0"},
		{"id":3,"url":"https://github.com/advisories/GHSA-gggg-hhhh-iiii","severity":"high","patched_versions":">=1.2.0"},
		{"id":4,"url":"https://github.com/advisories/GHSA-jjjj-kkkk-llll","severity":"high","patched_versions":">=1.2.0"}]`})
	verdict := policy.Verdict{Decision: policy.Block, References: []string{"1", "2", "3", "4"}}

	got := blockedMessage(context.Background(), deps, art, verdict)
	want := "Access is denied: pkg 1.0.0 is blocked by kurra policy because of advisories " +
		"GHSA-aaaa-bbbb-cccc (high), GHSA-dddd-eeee-ffff (critical), GHSA-gggg-hhhh-iiii (high) and 1 more. " +
		"Ask an administrator to review this decision."
	if got != want {
		t.Fatalf("message =\n%q\nwant\n%q", got, want)
	}
}

func TestBlockedMessage_NoLookupData(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "lodash", Version: "4.17.20"}

	got := blockedMessage(context.Background(), nil, art, policy.Verdict{Decision: policy.Block, References: []string{"GHSA-xxxx-yyyy-zzzz"}})
	want := "Access is denied: lodash 4.17.20 is blocked by kurra policy because of advisory GHSA-xxxx-yyyy-zzzz. Ask an administrator to review this decision."
	if got != want {
		t.Fatalf("with references only = %q, want %q", got, want)
	}

	got = blockedMessage(context.Background(), nil, art, policy.Verdict{Decision: policy.Block, Reasons: []string{"blocked by an administrator.\nSee ticket 12"}})
	want = "Access is denied: lodash 4.17.20 is blocked by kurra policy: blocked by an administrator. See ticket 12. Ask an administrator to review this decision."
	if got != want {
		t.Fatalf("with a reason only = %q, want %q", got, want)
	}
}

func TestBlockedMessage_OSVAdvisory(t *testing.T) {
	art := registry.Artifact{Ecosystem: "cargo", Name: "time", Version: "0.2.0"}
	deps := &Deps{OSV: stubOSVStore{records: []osv.AffectedRecord{{
		VulnerabilityID: "GHSA-wcg3-cvx6-7396",
		Severity:        []osv.Severity{{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}},
		Affected:        osv.Affected{Ranges: []osv.Range{{Events: []osv.Event{{Introduced: "0"}, {Fixed: "0.2.23"}}}}},
	}}}}

	got := blockedMessage(context.Background(), deps, art, policy.Verdict{Decision: policy.Block, References: []string{"GHSA-wcg3-cvx6-7396"}})
	want := "Access is denied: time 0.2.0 is blocked by kurra policy because of advisory GHSA-wcg3-cvx6-7396 (critical). " +
		"Use 0.2.23 or later, or ask an administrator to review this decision."
	if got != want {
		t.Fatalf("message =\n%q\nwant\n%q", got, want)
	}
}

func TestWriteRefused_BodyShapePerClient(t *testing.T) {
	const msg = "Access is denied: x 1.0.0 is blocked by kurra policy: flagged. Ask an administrator to review this decision."
	cases := []struct {
		ecosystem, method, contentType string
		check                          func(t *testing.T, body []byte)
	}{
		{"npm", http.MethodGet, "application/json; charset=utf-8", func(t *testing.T, b []byte) {
			var got struct{ Error string }
			if json.Unmarshal(b, &got) != nil || got.Error != msg {
				t.Fatalf("npm body %q", b)
			}
		}},
		{"docker", http.MethodGet, "application/json; charset=utf-8", func(t *testing.T, b []byte) {
			var got struct {
				Errors []struct{ Code, Message string }
			}
			if json.Unmarshal(b, &got) != nil || len(got.Errors) != 1 || got.Errors[0].Code != "BLOCKED" || got.Errors[0].Message != msg {
				t.Fatalf("docker body %q", b)
			}
		}},
		// Composer and Maven/uv match the content type exactly, without a charset.
		{"composer", http.MethodGet, "application/json", func(t *testing.T, b []byte) {
			var got struct{ Warning string }
			if json.Unmarshal(b, &got) != nil || got.Warning != msg {
				t.Fatalf("composer body %q", b)
			}
		}},
		{"maven", http.MethodGet, "application/problem+json", func(t *testing.T, b []byte) {
			var got struct {
				Status        int
				Title, Detail string
			}
			if json.Unmarshal(b, &got) != nil || got.Status != 451 || got.Title == "" || got.Detail != msg {
				t.Fatalf("maven body %q", b)
			}
		}},
		{"pypi", http.MethodGet, "application/problem+json", func(t *testing.T, b []byte) {
			if !strings.Contains(string(b), `"detail":"Access is denied`) {
				t.Fatalf("pypi body %q", b)
			}
		}},
		// A HEAD has no body to parse; Maven would report an empty problem.
		{"maven", http.MethodHead, "text/plain; charset=utf-8", func(*testing.T, []byte) {}},
		{"cargo", http.MethodGet, "text/plain; charset=utf-8", func(t *testing.T, b []byte) {
			if string(b) != msg+"\n" {
				t.Fatalf("cargo body %q", b)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.ecosystem+"/"+tc.method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(tc.method, "/x", nil)
			writeRefused(c, registry.Artifact{Ecosystem: tc.ecosystem}, msg)
			if rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("status %d", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.contentType {
				t.Fatalf("content type %q, want %q", got, tc.contentType)
			}
			tc.check(t, rec.Body.Bytes())
		})
	}
}

func TestHandleFetchError_BlockedBody(t *testing.T) {
	blockedErr := func(art registry.Artifact) error {
		return &cache.ErrArtifactBlocked{Artifact: art, Verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}}
	}
	run := func(art registry.Artifact) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
		if handleFetchError(c, Deps{}, art, blockedErr(art)) {
			t.Fatal("a blocked artifact must stop the request")
		}
		return rec
	}

	// npm prints a response body only when it is JSON with an error field.
	rec := run(registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"})
	var body struct {
		Error string `json:"error"`
	}
	if rec.Code != http.StatusUnavailableForLegalReasons || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("npm response %d %q", rec.Code, rec.Body.String())
	}
	want := "Access is denied: left-pad 1.3.0 is blocked by kurra policy: flagged. Ask an administrator to review this decision."
	if body.Error != want {
		t.Fatalf("npm error = %q, want %q", body.Error, want)
	}

	rec = run(registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.0"})
	want = "Access is denied: serde 1.0.0 is blocked by kurra policy: flagged. Ask an administrator to review this decision.\n"
	if rec.Code != http.StatusUnavailableForLegalReasons || rec.Body.String() != want {
		t.Fatalf("cargo response %d %q, want %q", rec.Code, rec.Body.String(), want)
	}
}
