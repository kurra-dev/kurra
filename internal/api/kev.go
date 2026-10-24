// kev.go adds CISA Known Exploited Vulnerabilities (KEV) data to the advisory
// responses. Like exploit likelihood it is display-only context: a missing
// store, a failed lookup or an advisory with no CVE on the catalogue omits the
// fields and never fails the read. Absence is not evidence of safety.
package api

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/kev"
)

// maxDetailKEV bounds the kev list of one advisory on the artifact detail; a
// CVE count above it is not worth the response size.
const maxDetailKEV = 5

// knownExploited is one entry of CISA's Known Exploited Vulnerabilities
// catalogue: a CVE CISA has listed as exploited in the wild. The wording
// belongs to the console; these are the catalogue's facts.
type knownExploited struct {
	// CVE is the catalogued CVE id.
	CVE               string `json:"cve"`
	VulnerabilityName string `json:"vulnerability_name"`
	VendorProject     string `json:"vendor_project"`
	Product           string `json:"product"`
	// DateAdded is when CISA listed the CVE (YYYY-MM-DD).
	DateAdded string `json:"date_added"`
	// DueDate is CISA's remediation due date for US federal civilian agencies
	// (YYYY-MM-DD); omitted when the catalogue gives none. It is not a deadline
	// for anyone else.
	DueDate string `json:"due_date,omitempty"`
	// RequiredAction is CISA's text, verbatim.
	RequiredAction string `json:"required_action"`
	// KnownRansomwareUse is true when CISA marks the CVE as used in ransomware
	// campaigns.
	KnownRansomwareUse bool `json:"known_ransomware_use"`
	// ReferenceURLs are links from the catalogue's notes: some are CISA's own,
	// the rest belong to other sites. Never null.
	ReferenceURLs []string `json:"reference_urls"`
} //@name KnownExploited

func newKnownExploited(e kev.Entry) knownExploited {
	k := knownExploited{
		CVE:                e.CVE,
		VulnerabilityName:  e.VulnerabilityName,
		VendorProject:      e.VendorProject,
		Product:            e.Product,
		DateAdded:          e.DateAdded.Format(time.DateOnly),
		RequiredAction:     e.RequiredAction,
		KnownRansomwareUse: e.KnownRansomware,
		ReferenceURLs:      slices.Clone(e.ReferenceURLs),
	}
	if k.ReferenceURLs == nil {
		k.ReferenceURLs = []string{}
	}
	if e.DueDate != nil {
		k.DueDate = e.DueDate.Format(time.DateOnly)
	}
	return k
}

// compareKEV orders entries most significant first: linked to ransomware, then
// listed earliest, then by CVE id so the order is stable.
func compareKEV(a, b kev.Entry) int {
	switch {
	case a.KnownRansomware != b.KnownRansomware:
		if a.KnownRansomware {
			return -1
		}
		return 1
	}
	return cmp.Or(a.DateAdded.Compare(b.DateAdded), cmp.Compare(a.CVE, b.CVE))
}

// kevView is what one request learns about the catalogue: whether it can be
// read at all, how fresh it is, and whether a lookup failed. It is shared by
// every advisory of the response, so the state is read once.
type kevView struct {
	reader   kev.Reader
	asOf     *string
	syncedAt *time.Time
	// failed is set when a lookup errored: the freshness is then withdrawn too,
	// so a reader never sees "as of" next to a signal that could not be read.
	failed bool
}

// newKEVView reads the catalogue's state. A missing store, an unreadable
// state or a catalogue that has never been applied leaves the view
// unavailable: no KEV field is then emitted, freshness included.
func newKEVView(ctx context.Context, deps Deps) *kevView {
	v := &kevView{}
	if deps.KEV == nil {
		return v
	}
	st, err := deps.KEV.GetState(ctx)
	if err != nil {
		slog.WarnContext(ctx, "kev: sync state lookup failed", "err", err)
		return v
	}
	if st.DateReleased.IsZero() {
		return v
	}
	v.reader = deps.KEV
	d := st.DateReleased.UTC().Format(time.DateOnly)
	v.asOf = &d
	if !st.LastSuccessAt.IsZero() {
		t := st.LastSuccessAt
		v.syncedAt = &t
	}
	return v
}

func (v *kevView) available() bool { return v != nil && v.reader != nil && !v.failed }

// freshness is the date of the catalogue in use and when it was last
// confirmed current, both nil when it is unavailable or a lookup failed.
func (v *kevView) freshness() (asOf *string, syncedAt *time.Time) {
	if !v.available() {
		return nil, nil
	}
	return v.asOf, v.syncedAt
}

// lookup returns each CVE set's catalogue entries, most significant first, with
// one query however many sets there are. A failed lookup marks the view failed
// and returns nil.
func (v *kevView) lookup(ctx context.Context, cves [][]string) [][]kev.Entry {
	if !v.available() {
		return nil
	}
	var all []string
	for _, c := range cves {
		all = append(all, c...)
	}
	out := make([][]kev.Entry, len(cves))
	if len(all) == 0 {
		return out
	}
	found, err := v.reader.Lookup(ctx, dedupeStrings(all))
	if err != nil {
		slog.WarnContext(ctx, "kev: lookup failed", "err", err)
		v.failed = true
		return nil
	}
	for i, ids := range cves {
		for _, id := range ids {
			if e, ok := found[id]; ok {
				out[i] = append(out[i], e)
			}
		}
		slices.SortFunc(out[i], compareKEV)
	}
	return out
}

// kevRow is the row-level reading of one list row's advisories.
type kevRow struct {
	worst      *knownExploited
	count      int
	ransomware bool
}

// summariseKEV folds the entries of every advisory of a row, the full set and
// not only the listed ones, into the row's reading: the most significant
// entry, how many advisories have one, and whether any is linked to ransomware.
func summariseKEV(perAdvisory [][]kev.Entry) kevRow {
	var r kevRow
	var worst *kev.Entry
	for _, entries := range perAdvisory {
		if len(entries) == 0 {
			continue
		}
		r.count++
		for i := range entries {
			if entries[i].KnownRansomware {
				r.ransomware = true
			}
			if worst == nil || compareKEV(entries[i], *worst) < 0 {
				worst = &entries[i]
			}
		}
	}
	if worst != nil {
		k := newKnownExploited(*worst)
		r.worst = &k
	}
	return r
}
