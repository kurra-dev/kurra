package kev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kurra-dev/kurra/internal/cveid"
)

// Field length caps, in bytes. The longest live values are far below them.
const (
	maxNameBytes    = 2048 // vulnerability name and required action
	maxProductBytes = 512  // vendor and product
	maxURLBytes     = 512

	// clockSkew is how far ahead of this host's clock a release time may be.
	clockSkew = 24 * time.Hour
)

// NoRedirect is the http.Client CheckRedirect policy for the catalogue: it
// answers a redirect with the redirect itself, which Fetch then refuses. The
// feed does not redirect, so any redirect is unexpected.
func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Client downloads the catalogue. HTTP must be a guarded client; there is no
// fallback to http.DefaultClient.
type Client struct {
	HTTP *http.Client
	// URL defaults to CurrentURL; tests point it at a local server.
	URL string
	// Now is overridable by tests.
	Now func() time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Fetch downloads and validates the catalogue.
func (c *Client) Fetch(ctx context.Context) (Feed, error) {
	if c.HTTP == nil {
		return Feed{}, errors.New("kev: no HTTP client")
	}
	target := c.URL
	if target == "" {
		target = CurrentURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Feed{}, fmt.Errorf("kev: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Feed{}, fmt.Errorf("kev: fetch catalogue: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Feed{}, fmt.Errorf("kev: fetch catalogue: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		return Feed{}, fmt.Errorf("kev: read catalogue: %w", err)
	}
	if len(body) > MaxBodyBytes {
		return Feed{}, fmt.Errorf("kev: catalogue is over %d bytes", MaxBodyBytes)
	}
	return ParseFeed(bytes.NewReader(body), c.now())
}

// The catalogue's JSON. Only the fields kurra uses are declared: the feed also
// carries arrays and flags this does not read, and an undeclared field is
// ignored whatever its type.
type rawFeed struct {
	CatalogVersion  string     `json:"catalogVersion"`
	DateReleased    string     `json:"dateReleased"`
	Count           int        `json:"count"`
	Vulnerabilities []rawEntry `json:"vulnerabilities"`
}

type rawEntry struct {
	CVEID                      string `json:"cveID"`
	VendorProject              string `json:"vendorProject"`
	Product                    string `json:"product"`
	VulnerabilityName          string `json:"vulnerabilityName"`
	DateAdded                  string `json:"dateAdded"`
	RequiredAction             string `json:"requiredAction"`
	DueDate                    string `json:"dueDate"`
	KnownRansomwareCampaignUse string `json:"knownRansomwareCampaignUse"`
	Notes                      string `json:"notes"`
}

// ParseFeed validates a catalogue and returns it ready to apply. It returns
// facts (declared and seen counts, skipped entries) and does not log. An
// entry that fails validation is skipped and counted; a catalogue with an
// empty entry list or too many skips is refused.
func ParseFeed(r io.Reader, now time.Time) (Feed, error) {
	var raw rawFeed
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return Feed{}, fmt.Errorf("kev: decode catalogue: %w", err)
	}
	released, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw.DateReleased))
	if err != nil {
		return Feed{}, fmt.Errorf("kev: unreadable dateReleased %q", truncate(raw.DateReleased, 40))
	}
	if released.After(now.Add(clockSkew)) {
		return Feed{}, fmt.Errorf("kev: dateReleased %s is in the future", released.UTC().Format(time.RFC3339))
	}
	total := len(raw.Vulnerabilities)
	if total == 0 {
		return Feed{}, ErrEmptyCatalogue
	}

	feed := Feed{
		DateReleased:   released.UTC().Truncate(time.Microsecond),
		CatalogVersion: truncate(raw.CatalogVersion, 40),
		DeclaredCount:  raw.Count,
		Total:          total,
	}
	seen := make(map[string]bool, total)
	for _, e := range raw.Vulnerabilities {
		id := strings.ToUpper(strings.TrimSpace(e.CVEID))
		if !cveid.Valid(id) || seen[id] {
			feed.Skipped++
			continue
		}
		seen[id] = true
		feed.Present = append(feed.Present, id)

		added, err := time.Parse(time.DateOnly, strings.TrimSpace(e.DateAdded))
		if err != nil {
			feed.Skipped++
			continue
		}
		entry := Entry{
			CVE:               id,
			VendorProject:     clean(e.VendorProject, maxProductBytes),
			Product:           clean(e.Product, maxProductBytes),
			VulnerabilityName: clean(e.VulnerabilityName, maxNameBytes),
			RequiredAction:    clean(e.RequiredAction, maxNameBytes),
			DateAdded:         added.UTC(),
			KnownRansomware:   strings.EqualFold(strings.TrimSpace(e.KnownRansomwareCampaignUse), "Known"),
			ReferenceURLs:     references(e.Notes, id),
		}
		if due, err := time.Parse(time.DateOnly, strings.TrimSpace(e.DueDate)); err == nil {
			d := due.UTC()
			entry.DueDate = &d
		}
		feed.Entries = append(feed.Entries, entry)
	}
	if limit := max(3, total/500); feed.Skipped > limit {
		return Feed{}, fmt.Errorf("%w: %d of %d entries, limit %d", ErrTooManySkipped, feed.Skipped, total, limit)
	}
	return feed, nil
}

// clean trims third-party text, drops control and bidirectional-override
// characters, and cuts it to limit bytes on a rune boundary.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), isBidiOverride(r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// isBidiOverride reports the bidirectional embedding, override and isolate
// characters (U+202A to U+202E and U+2066 to U+2069), which can make text
// display in a different order from the one it is stored in.
func isBidiOverride(r rune) bool {
	return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return clean(s, n)
}

// urlRun finds https links inside free text. Parentheses are allowed in the
// match and balanced afterwards; whitespace, semicolons, commas, quotes and
// angle brackets end it.
var urlRun = regexp.MustCompile(`https://[^\s;,"'<>]+`)

// references returns the https links in an entry's notes: at most
// MaxReferences, CISA's own first, then the entry's own NVD page, then the
// rest in the order given. The notes are prose-prefixed and punctuated
// ("BOD 26-04: https://www.cisa.gov/..., see ..."), so links are found
// anywhere in the text and trimmed of trailing punctuation.
func references(notes, cve string) []string {
	var cisa, nvd, rest []string
	seen := map[string]bool{}
	for _, m := range urlRun.FindAllString(notes, -1) {
		m = trimLink(m)
		if len(m) > maxURLBytes || seen[m] {
			continue
		}
		u, err := url.Parse(m)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			continue
		}
		seen[m] = true
		host := strings.ToLower(u.Hostname())
		switch {
		case host == "cisa.gov" || strings.HasSuffix(host, ".cisa.gov"):
			cisa = append(cisa, m)
		case host == "nvd.nist.gov" && strings.EqualFold(strings.TrimSuffix(u.Path, "/"), "/vuln/detail/"+cve):
			nvd = append(nvd, m)
		default:
			rest = append(rest, m)
		}
	}
	out := append(append(cisa, nvd...), rest...)
	if len(out) > MaxReferences {
		out = out[:MaxReferences]
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// trimLink removes sentence punctuation the match picked up after a link, and
// a closing parenthesis that has no opening one inside the link.
func trimLink(s string) string {
	for {
		trimmed := strings.TrimRight(s, ".:!?")
		if strings.HasSuffix(trimmed, ")") && strings.Count(trimmed, ")") > strings.Count(trimmed, "(") {
			trimmed = strings.TrimSuffix(trimmed, ")")
		}
		if trimmed == s {
			return s
		}
		s = trimmed
	}
}
