package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeImageSource pages a fixed image list by index, honoring the decision
// filter.
type fakeImageSource struct {
	rows  []ImageAdvisoryRow
	calls int
}

func (f *fakeImageSource) ListImageAdvisories(_ context.Context, principal auth.Principal, flt ImageAdvisoryFilter) (ImageAdvisoryPage, error) {
	f.calls++
	if principal.TenantID != "t1" || principal.OrganizationID != "org1" {
		return ImageAdvisoryPage{}, errors.New("listed for the wrong tenant or organization")
	}
	var rows []ImageAdvisoryRow
	for _, r := range f.rows {
		d := r.Decision
		if d == "" {
			d = decisionNotEvaluated
		}
		if len(flt.Decisions) == 0 || slices.Contains(flt.Decisions, d) {
			rows = append(rows, r)
		}
	}
	start := 0
	if flt.Cursor != "" {
		start, _ = strconv.Atoi(flt.Cursor)
	}
	end := min(start+flt.Limit, len(rows))
	page := ImageAdvisoryPage{Rows: rows[start:end], HasMore: end < len(rows), Total: len(rows)}
	if page.HasMore {
		page.NextCursor = strconv.Itoa(end)
	}
	return page, nil
}

func (f *fakeImageSource) ImageVulnerabilities(_ context.Context, principal auth.Principal, name, digest string) (ImageVulnerabilityReport, error) {
	for _, r := range f.rows {
		if r.Name == name && r.Digest == digest && principal.TenantID == "t1" {
			return ImageVulnerabilityReport{Checked: true, Advisories: r.Advisories, CheckedAt: r.CheckedAt, Stale: r.Stale}, nil
		}
	}
	return ImageVulnerabilityReport{Reason: "no SBOM was generated for this image"}, nil
}

const imageAdvisories = `[{"id":"CVE-2026-1","title":"overflow","severity":"critical","aliases":["DSA-1"],` +
	`"packages":[{"purl":"pkg:deb/debian/libssl3@3.0.11-1","name":"libssl3","version":"3.0.11-1","fixed_in":"3.0.15-1"}]},` +
	`{"id":"GHSA-x","severity":"low"}]`

func imageAdvisory(name, decision string) ImageAdvisoryRow {
	return ImageAdvisoryRow{
		Name: name, Digest: "sha256:" + name, Decision: decision, PackageCount: 3, FixableCount: 1, CheckedAt: time.Now(),
		Advisories: json.RawMessage(imageAdvisories),
	}
}

// An image's detail lists its vulnerabilities with the packages they affect;
// one not evaluated says why, and only a manifest by digest is checked.
func TestImageVulnerabilitiesForDetail(t *testing.T) {
	deps := Deps{ImageAdvisories: &fakeImageSource{rows: []ImageAdvisoryRow{imageAdvisory("library/app", "")}}}
	principal := auth.Principal{TenantID: "t1", OrganizationID: "org1"}
	st := imageVulnerabilitiesForDetail(context.Background(), deps, principal, "library/app", "manifests/sha256:library/app")
	if st.Status != "checked" || len(st.Advisories) != 2 || st.Advisories[0].ID != "CVE-2026-1" {
		t.Fatalf("status = %+v", st)
	}
	p := st.Advisories[0].Packages
	if len(p) != 1 || p[0].Name != "libssl3" || p[0].Version != "3.0.11-1" || p[0].FixedIn != "3.0.15-1" {
		t.Errorf("packages = %+v", p)
	}
	if st := imageVulnerabilitiesForDetail(context.Background(), deps, principal, "library/other", "manifests/sha256:other"); st.Status != "not_checked" || st.Reason == "" {
		t.Errorf("an image not evaluated: %+v", st)
	}
	if st := imageVulnerabilitiesForDetail(context.Background(), deps, principal, "library/app", "manifests/latest"); st.Status != "not_checked" {
		t.Errorf("a tag: %+v", st)
	}
}

// reportSource answers every image with one report.
type reportSource struct {
	fakeImageSource
	report ImageVulnerabilityReport
}

func (s *reportSource) ImageVulnerabilities(context.Context, auth.Principal, string, string) (ImageVulnerabilityReport, error) {
	return s.report, nil
}

// The detail says where an image's evaluation stands, with the packages that
// cannot be checked and those awaiting data; a source that gives no state is
// read from Checked and Stale.
func TestImageVulnerabilitiesForDetail_Evaluation(t *testing.T) {
	principal := auth.Principal{TenantID: "t1", OrganizationID: "org1"}
	detail := func(r ImageVulnerabilityReport) vulnerabilityStatus {
		return imageVulnerabilitiesForDetail(context.Background(), Deps{ImageAdvisories: &reportSource{report: r}}, principal, "library/app", "manifests/sha256:a")
	}

	st := detail(ImageVulnerabilityReport{Reason: "queued", State: "pending", ReasonCode: "queued"})
	if st.Status != "not_checked" || st.Image == nil || st.Image.State != "pending" || st.Image.Reason != "queued" {
		t.Errorf("pending: %+v %+v", st, st.Image)
	}

	st = detail(ImageVulnerabilityReport{
		Checked: true, Advisories: json.RawMessage(imageAdvisories), CheckedAt: time.Now(), State: "evaluated",
		Awaiting:    []string{"pkg:apk/wolfi/glibc@2.40-r1"},
		Unevaluated: []ImageUnevaluated{{Code: "covered_by_os_package", Detail: "python3-jwt", Purls: []string{"pkg:pypi/pyjwt@2.3.0"}}},
	})
	if st.Status != "checked" || st.Image == nil || st.Image.State != "evaluated" {
		t.Fatalf("evaluated: %+v %+v", st, st.Image)
	}
	if len(st.Image.Awaiting) != 1 || len(st.Image.Unevaluated) != 1 || st.Image.Unevaluated[0].Detail != "python3-jwt" || st.Image.Unevaluated[0].Purls[0] != "pkg:pypi/pyjwt@2.3.0" {
		t.Errorf("packages not checked: %+v", st.Image)
	}

	for _, c := range []struct {
		report ImageVulnerabilityReport
		want   string
	}{
		{ImageVulnerabilityReport{Reason: "no SBOM"}, "not_evaluated"},
		{ImageVulnerabilityReport{Checked: true, Advisories: json.RawMessage(`[]`)}, "evaluated"},
		{ImageVulnerabilityReport{Checked: true, Advisories: json.RawMessage(`[]`), Stale: true}, "stale"},
	} {
		if st := detail(c.report); st.Image == nil || st.Image.State != c.want {
			t.Errorf("%+v: image = %+v; want state %s", c.report, st.Image, c.want)
		}
	}
}

type advisoriesBody struct {
	Data []securityAdvisoryRow `json:"data"`
	Meta securityAdvisoryMeta  `json:"meta"`
}

func listAdvisories(t *testing.T, deps Deps, query string) (int, advisoriesBody) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories?"+query, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
	listSecurityAdvisoriesHandler(deps)(c)
	var body advisoriesBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil && w.Code == http.StatusOK {
		t.Fatal(err)
	}
	return w.Code, body
}

func packageRows(names ...string) []advisory.TenantAdvisoryRow {
	var rows []advisory.TenantAdvisoryRow
	for _, n := range names {
		rows = append(rows, advisory.TenantAdvisoryRow{Ecosystem: "npm", Name: n, Version: "1.0.0",
			Entry: advisory.Entry{Advisories: json.RawMessage(`[{"id":1,"severity":"high"}]`), CheckedAt: time.Now()}})
	}
	return rows
}

// Walking every page lists each image, then each package, exactly once, with
// the total of both, whatever the page size.
func TestSecurityAdvisories_ImagesThenPackages(t *testing.T) {
	images := &fakeImageSource{rows: []ImageAdvisoryRow{imageAdvisory("img-a", ""), imageAdvisory("img-b", ""), imageAdvisory("img-c", "")}}
	deps := Deps{
		Advisory:        advisory.NewResolver(&pagingAdvisoryStore{rows: packageRows("p1", "p2", "p3", "p4")}, time.Hour, nil),
		ImageAdvisories: images,
	}
	want := "img-a,img-b,img-c,p1,p2,p3,p4"
	for _, limit := range []int{1, 2, 3, 4, 5, 7, 50} {
		var got []string
		cursor := ""
		for pages := 0; ; pages++ {
			if pages > 20 {
				t.Fatalf("limit %d: did not end", limit)
			}
			q := "limit=" + strconv.Itoa(limit)
			if cursor != "" {
				q += "&cursor=" + url.QueryEscape(cursor)
			}
			code, body := listAdvisories(t, deps, q)
			if code != http.StatusOK {
				t.Fatalf("limit %d: status %d", limit, code)
			}
			if body.Meta.Total == nil || *body.Meta.Total != 7 {
				total := -1
				if body.Meta.Total != nil {
					total = *body.Meta.Total
				}
				t.Errorf("limit %d page %d: total = %d, want 7", limit, pages, total)
			}
			if len(body.Data) > limit {
				t.Errorf("limit %d: page of %d rows", limit, len(body.Data))
			}
			for _, r := range body.Data {
				got = append(got, r.Name)
			}
			if !body.Meta.HasMore {
				break
			}
			cursor = body.Meta.NextCursor
		}
		if strings.Join(got, ",") != want {
			t.Errorf("limit %d: rows %v, want %s", limit, got, want)
		}
	}
}

// An image row says what it is, what it has and what was decided.
func TestSecurityAdvisories_ImageRow(t *testing.T) {
	deps := Deps{
		Advisory:        advisory.NewResolver(&pagingAdvisoryStore{}, time.Hour, nil),
		ImageAdvisories: &fakeImageSource{rows: []ImageAdvisoryRow{imageAdvisory("library/app", "block")}},
	}
	_, body := listAdvisories(t, deps, "")
	if len(body.Data) != 1 {
		t.Fatalf("rows = %+v", body.Data)
	}
	r := body.Data[0]
	if r.Kind != "image" || r.Ecosystem != "docker" || r.Version != "sha256:library/app" || r.WorstSeverity != "critical" || r.AdvisoryCount != 2 {
		t.Errorf("row = %+v", r)
	}
	if r.PackageCount == nil || *r.PackageCount != 3 || r.FixableCount == nil || *r.FixableCount != 1 || r.Decision == nil || *r.Decision != "block" {
		t.Errorf("image fields = %+v", r)
	}
	if len(r.Advisories) != 2 || r.Advisories[0].ID != "CVE-2026-1" || !slices.Contains(r.Advisories[0].Aliases, "DSA-1") {
		t.Errorf("advisories = %+v", r.Advisories)
	}
	if p := r.Advisories[0].Packages; len(p) != 1 || p[0].Name != "libssl3" || p[0].FixedIn != "3.0.15-1" {
		t.Errorf("affected packages = %+v", p)
	}
}

// An ecosystem filter without docker leaves images out, and an image cursor
// then restarts the package rows instead of failing; a cursor from before
// images were listed still reads the packages.
func TestSecurityAdvisories_FiltersAndOldCursors(t *testing.T) {
	images := &fakeImageSource{rows: []ImageAdvisoryRow{imageAdvisory("img-a", "")}}
	deps := Deps{
		Advisory:        advisory.NewResolver(&pagingAdvisoryStore{rows: packageRows("p1", "p2")}, time.Hour, nil),
		ImageAdvisories: images,
	}
	_, body := listAdvisories(t, deps, "ecosystem=npm")
	if len(body.Data) != 2 || body.Data[0].Kind != "package" || images.calls != 0 {
		t.Errorf("ecosystem=npm: rows %+v, image source called %d times", body.Data, images.calls)
	}
	if code, body := listAdvisories(t, deps, "ecosystem=npm&cursor="+url.QueryEscape(imageCursorPrefix+"1")); code != http.StatusOK || len(body.Data) != 2 {
		t.Errorf("an image cursor with images filtered out: %d, %+v", code, body.Data)
	}
	// The fake package store ignores the ecosystem filter; the real one has no
	// docker rows.
	_, body = listAdvisories(t, deps, "ecosystem=docker")
	if len(body.Data) == 0 || body.Data[0].Kind != "image" {
		t.Errorf("ecosystem=docker: rows %+v", body.Data)
	}
	_, first := listAdvisories(t, Deps{Advisory: deps.Advisory}, "limit=1")
	if code, body := listAdvisories(t, deps, "cursor="+url.QueryEscape(first.Meta.NextCursor)); code != http.StatusOK || len(body.Data) != 1 || body.Data[0].Name != "p2" {
		t.Errorf("an old package cursor: %d, %+v", code, body.Data)
	}
}

// The decision filter applies to images too.
func TestSecurityAdvisories_ImageDecisionFilter(t *testing.T) {
	images := &fakeImageSource{rows: []ImageAdvisoryRow{imageAdvisory("img-block", "block"), imageAdvisory("img-allow", "allow")}}
	deps := Deps{
		Advisory:        advisory.NewResolver(&pagingAdvisoryStore{}, time.Hour, nil),
		ImageAdvisories: images,
	}
	_, body := listAdvisories(t, deps, "decision=block")
	if len(body.Data) != 1 || body.Data[0].Name != "img-block" {
		t.Errorf("decision=block: %+v", body.Data)
	}
}
