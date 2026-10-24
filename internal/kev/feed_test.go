package kev

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var testNow = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

func entry(id string, overrides map[string]any) map[string]any {
	e := map[string]any{
		"cveID":                      id,
		"vendorProject":              "Vendor",
		"product":                    "Product",
		"vulnerabilityName":          "Vendor Product Flaw",
		"dateAdded":                  "2025-01-23",
		"shortDescription":           "ignored",
		"requiredAction":             "Apply updates.",
		"dueDate":                    "2025-02-13",
		"knownRansomwareCampaignUse": "Unknown",
		"forensicTriage":             "No",
		"notes":                      "",
		"cwes":                       []string{"CWE-79"},
	}
	maps.Copy(e, overrides)
	return e
}

func catalogue(t *testing.T, released string, count int, entries ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"title":           "CISA Catalog of Known Exploited Vulnerabilities",
		"catalogVersion":  "2026.10.23",
		"dateReleased":    released,
		"count":           count,
		"vulnerabilities": entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func parse(t *testing.T, body string) (Feed, error) {
	t.Helper()
	return ParseFeed(strings.NewReader(body), testNow)
}

func TestParseFeed_Valid(t *testing.T) {
	body := catalogue(t, "2026-10-23T19:30:18.9209Z", 2,
		entry("CVE-2020-11023", map[string]any{"knownRansomwareCampaignUse": "Known"}),
		entry("CVE-2026-106931", map[string]any{"dueDate": ""}),
	)
	f, err := parse(t, body)
	if err != nil {
		t.Fatal(err)
	}
	if f.CatalogVersion != "2026.10.23" || f.DeclaredCount != 2 || f.Total != 2 || f.Skipped != 0 {
		t.Errorf("facts = %+v", f)
	}
	if want := time.Date(2026, 10, 23, 19, 30, 18, 920_900_000, time.UTC); !f.DateReleased.Equal(want) {
		t.Errorf("DateReleased = %s, want %s", f.DateReleased, want)
	}
	if !slices.Equal(f.Present, []string{"CVE-2020-11023", "CVE-2026-106931"}) || len(f.Entries) != 2 {
		t.Fatalf("present/entries = %v / %d", f.Present, len(f.Entries))
	}
	a, b := f.Entries[0], f.Entries[1]
	if !a.KnownRansomware || b.KnownRansomware {
		t.Errorf("ransomware flags = %v %v, want true false", a.KnownRansomware, b.KnownRansomware)
	}
	if a.DueDate == nil || !a.DueDate.Equal(time.Date(2025, 2, 13, 0, 0, 0, 0, time.UTC)) || b.DueDate != nil {
		t.Errorf("due dates = %v %v", a.DueDate, b.DueDate)
	}
	if a.ReferenceURLs == nil || b.ReferenceURLs == nil {
		t.Error("ReferenceURLs must never be nil")
	}
}

func TestParseFeed_DateReleasedTruncatedToMicrosecond(t *testing.T) {
	f, err := parse(t, catalogue(t, "2026-10-23T19:30:18.9209005Z", 1, entry("CVE-2026-0001", nil)))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 10, 23, 19, 30, 18, 920_900_000, time.UTC); !f.DateReleased.Equal(want) {
		t.Errorf("DateReleased = %s, want %s", f.DateReleased.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}
}

func TestParseFeed_UnknownFieldsIgnored(t *testing.T) {
	// forensicTriage is a string and cwes an array in the real feed; a field kurra
	// does not declare must be ignored whatever its type.
	body := `{"catalogVersion":"x","dateReleased":"2026-10-23T00:00:00Z","count":1,"extra":{"a":1},
	  "vulnerabilities":[{"cveID":"CVE-2026-0001","dateAdded":"2026-01-01","forensicTriage":"Yes","cwes":["CWE-1"],"future":[1,2]}]}`
	f, err := parse(t, body)
	if err != nil || len(f.Entries) != 1 {
		t.Fatalf("entries = %d, err = %v", len(f.Entries), err)
	}
}

func TestParseFeed_CountMismatchIsReportedNotFatal(t *testing.T) {
	f, err := parse(t, catalogue(t, "2026-10-23T00:00:00Z", 99, entry("CVE-2026-0001", nil)))
	if err != nil {
		t.Fatal(err)
	}
	if f.DeclaredCount != 99 || f.Total != 1 {
		t.Errorf("DeclaredCount/Total = %d/%d, want 99/1", f.DeclaredCount, f.Total)
	}
}

func TestParseFeed_SkippedEntries(t *testing.T) {
	body := catalogue(t, "2026-10-23T00:00:00Z", 6,
		entry("CVE-2026-0001", nil),
		entry("CVE-2026-0001", map[string]any{"vulnerabilityName": "duplicate"}), // duplicate id
		entry("not-a-cve", nil),
		entry("CVE-2026-0002", map[string]any{"dateAdded": "yesterday"}), // valid id, bad field
		entry("  cve-2026-0003 ", nil),                                   // mangled but fixable
		entry("CVE-2026-0004", nil),
	)
	f, err := parse(t, body)
	if err != nil {
		t.Fatal(err)
	}
	if f.Skipped != 3 {
		t.Errorf("Skipped = %d, want 3 (duplicate, bad id, bad dateAdded)", f.Skipped)
	}
	wantPresent := []string{"CVE-2026-0001", "CVE-2026-0002", "CVE-2026-0003", "CVE-2026-0004"}
	if !slices.Equal(f.Present, wantPresent) {
		t.Errorf("Present = %v, want %v (an entry with a valid id but a bad field stays present)", f.Present, wantPresent)
	}
	var upserted []string
	for _, e := range f.Entries {
		upserted = append(upserted, e.CVE)
	}
	if want := []string{"CVE-2026-0001", "CVE-2026-0003", "CVE-2026-0004"}; !slices.Equal(upserted, want) {
		t.Errorf("entries = %v, want %v", upserted, want)
	}
	if f.Entries[0].VulnerabilityName != "Vendor Product Flaw" {
		t.Error("the first of two duplicate ids must win")
	}
}

func TestParseFeed_TooManySkippedRejected(t *testing.T) {
	entries := []map[string]any{entry("CVE-2026-0001", nil)}
	for range 4 { // limit for 5 entries is max(3, 5/500) = 3
		entries = append(entries, entry("bad", nil))
	}
	_, err := parse(t, catalogue(t, "2026-10-23T00:00:00Z", 5, entries...))
	if !errors.Is(err, ErrTooManySkipped) {
		t.Errorf("err = %v, want ErrTooManySkipped", err)
	}
}

func TestParseFeed_AllSkippedLeavesPresentEmpty(t *testing.T) {
	f, err := parse(t, catalogue(t, "2026-10-23T00:00:00Z", 3, entry("bad", nil), entry("worse", nil), entry("", nil)))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Present) != 0 || f.Skipped != 3 {
		t.Errorf("present=%v skipped=%d, want empty and 3 (Apply refuses an empty Present)", f.Present, f.Skipped)
	}
}

func TestParseFeed_EmptyArrayRejected(t *testing.T) {
	_, err := parse(t, catalogue(t, "2026-10-23T00:00:00Z", 0))
	if !errors.Is(err, ErrEmptyCatalogue) {
		t.Errorf("err = %v, want ErrEmptyCatalogue", err)
	}
}

func TestParseFeed_DateReleased(t *testing.T) {
	ok := entry("CVE-2026-0001", nil)
	if _, err := parse(t, catalogue(t, testNow.Add(23*time.Hour).Format(time.RFC3339), 1, ok)); err != nil {
		t.Errorf("a release within the clock-skew tolerance was rejected: %v", err)
	}
	for _, released := range []string{testNow.Add(25 * time.Hour).Format(time.RFC3339), "not a date", ""} {
		if _, err := parse(t, catalogue(t, released, 1, ok)); err == nil {
			t.Errorf("dateReleased %q accepted", released)
		}
	}
}

func TestParseFeed_MalformedJSON(t *testing.T) {
	for _, body := range []string{``, `[]`, `{"vulnerabilities":`, `{"dateReleased":5}`} {
		if _, err := parse(t, body); err == nil {
			t.Errorf("%q accepted", body)
		}
	}
}

func TestParseFeed_SanitisesText(t *testing.T) {
	long := strings.Repeat("é", 2000) // 4,000 bytes
	f, err := parse(t, catalogue(t, "2026-10-23T00:00:00Z", 1, entry("CVE-2026-0001", map[string]any{
		"vendorProject":     "  Vendor" + string(rune(0x202E)) + " Corp \x00\x07 ",
		"product":           "a" + string(rune(0x2066)) + "b\tc\nd",
		"vulnerabilityName": long,
		"requiredAction":    "Apply\u0085 now",
	})))
	if err != nil {
		t.Fatal(err)
	}
	e := f.Entries[0]
	if e.VendorProject != "Vendor Corp" {
		t.Errorf("VendorProject = %q", e.VendorProject)
	}
	if e.Product != "ab c d" {
		t.Errorf("Product = %q", e.Product)
	}
	if e.RequiredAction != "Apply now" {
		t.Errorf("RequiredAction = %q", e.RequiredAction)
	}
	if len(e.VulnerabilityName) > maxNameBytes || len(e.VulnerabilityName)%2 != 0 || strings.ContainsRune(e.VulnerabilityName, '�') {
		t.Errorf("name was cut inside a rune or not at all: %d bytes", len(e.VulnerabilityName))
	}
}

func TestReferences(t *testing.T) {
	const cve = "CVE-2020-11023"
	cases := []struct {
		name, notes string
		want        []string
	}{
		{"none", "", []string{}},
		{"prose prefix inside a token",
			"BOD 26-04: https://www.cisa.gov/news-events/directives/bod-26-04 ; Forensics Triage Requirements: https://www.cisa.gov/forensics ; https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
			[]string{"https://www.cisa.gov/news-events/directives/bod-26-04", "https://www.cisa.gov/forensics", "https://nvd.nist.gov/vuln/detail/CVE-2020-11023"}},
		{"the real jquery entry",
			"This vulnerability could affect an open-source component. For more information, please see: https://github.com/jquery/jquery/security/advisories/GHSA-jpcq-cgw6-v4j6 ; https://blog.jquery.com/2020/04/10/jquery-3-5-0-released/ ; https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
			[]string{"https://nvd.nist.gov/vuln/detail/CVE-2020-11023", "https://github.com/jquery/jquery/security/advisories/GHSA-jpcq-cgw6-v4j6", "https://blog.jquery.com/2020/04/10/jquery-3-5-0-released/"}},
		{"comma list inside one token", "https://a.example/1, https://b.example/2, https://c.example/3", []string{"https://a.example/1", "https://b.example/2", "https://c.example/3"}},
		{"trailing punctuation", `see https://a.example/x. and https://b.example/y? and https://c.example/z", then "https://d.example/w",`,
			[]string{"https://a.example/x", "https://b.example/y", "https://c.example/z", "https://d.example/w"}},
		{"balanced parentheses stay", "https://draytek.example/security-advisory/vigor-(cve-2020-14472)", []string{"https://draytek.example/security-advisory/vigor-(cve-2020-14472)"}},
		{"wrapping parentheses go", "(https://a.example/x)", []string{"https://a.example/x"}},
		{"userinfo is dropped", "https://user:pw@evil.example/x ; https://ok.example/y", []string{"https://ok.example/y"}},
		{"http is dropped", "http://insecure.example/x ; https://ok.example/y", []string{"https://ok.example/y"}},
		{"duplicates collapse", "https://a.example/x ; https://a.example/x.", []string{"https://a.example/x"}},
		{"a non-ASCII link survives", "https://example.com/a＿b", []string{"https://example.com/a＿b"}},
		{"too long is dropped", "https://example.com/" + strings.Repeat("a", 600) + " ; https://ok.example/y", []string{"https://ok.example/y"}},
		{"capped at five, NVD kept",
			"https://a.example/1 ; https://b.example/2 ; https://c.example/3 ; https://d.example/4 ; https://e.example/5 ; https://f.example/6 ; https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
			[]string{"https://nvd.nist.gov/vuln/detail/CVE-2020-11023", "https://a.example/1", "https://b.example/2", "https://c.example/3", "https://d.example/4"}},
		{"another CVE's NVD page is an ordinary link", "https://a.example/1 ; https://nvd.nist.gov/vuln/detail/CVE-2099-1",
			[]string{"https://a.example/1", "https://nvd.nist.gov/vuln/detail/CVE-2099-1"}},
		{"a look-alike CISA host is not CISA", "https://a.example/1 ; https://notcisa.gov/x ; https://cisa.gov.evil.example/y",
			[]string{"https://a.example/1", "https://notcisa.gov/x", "https://cisa.gov.evil.example/y"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := references(tc.notes, cve); !slices.Equal(got, tc.want) {
				t.Errorf("references = %q\nwant %q", got, tc.want)
			}
		})
	}
}

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	hc := srv.Client()
	hc.CheckRedirect = NoRedirect
	return &Client{HTTP: hc, URL: srv.URL, Now: func() time.Time { return testNow }}
}

func TestClient_Fetch_OK(t *testing.T) {
	var accept string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		_, _ = w.Write([]byte(catalogue(t, "2026-10-23T00:00:00Z", 1, entry("CVE-2026-0001", nil))))
	})
	f, err := c.Fetch(context.Background())
	if err != nil || len(f.Entries) != 1 {
		t.Fatalf("entries = %d, err = %v", len(f.Entries), err)
	}
	if accept != "application/json" {
		t.Errorf("Accept = %q", accept)
	}
}

func TestClient_Fetch_Refusals(t *testing.T) {
	cases := []struct {
		name string
		h    http.HandlerFunc
	}{
		{"server error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) }},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) }},
		{"oversize body", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"x":"` + strings.Repeat("a", MaxBodyBytes) + `"}`))
		}},
		{"not json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := serve(t, tc.h).Fetch(context.Background()); err == nil {
				t.Error("Fetch succeeded")
			}
		})
	}
}

func TestClient_Fetch_NeverFollowsARedirect(t *testing.T) {
	var elsewhere atomic.Int32
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			elsewhere.Add(1)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusMovedPermanently)
	})
	if _, err := c.Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "301") {
		t.Errorf("err = %v, want a refusal naming status 301", err)
	}
	if elsewhere.Load() != 0 {
		t.Error("the redirect target was requested")
	}
}

func TestClient_Fetch_NoHTTPClientIsAnError(t *testing.T) {
	if _, err := (&Client{}).Fetch(context.Background()); err == nil {
		t.Error("a nil HTTP client must be an error, never http.DefaultClient")
	}
}

func TestNoRedirect(t *testing.T) {
	if err := NoRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("NoRedirect = %v, want http.ErrUseLastResponse", err)
	}
}
