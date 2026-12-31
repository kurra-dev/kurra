// epss.go adds exploit-likelihood (EPSS) data and OSV freshness to the
// advisory responses. Both are display-only context: a missing store, a failed
// lookup or an unscored advisory omits the fields and never fails the read.
package api

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/cveid"
	"github.com/kurra-dev/kurra/internal/epss"
	"github.com/kurra-dev/kurra/internal/kev"
	"github.com/kurra-dev/kurra/internal/osv"
)

// exploitPrediction is one advisory's EPSS reading: the chance, as a 0 to 1
// probability, that its CVE is exploited in the next 30 days, and where that
// ranks. Absent when the advisory has no scored CVE, never zero. The tier
// names follow the NIST SP 800-30 likelihood vocabulary but the thresholds
// are kurra's own, not FIRST's: very_high is a probability of 0.90 or more,
// high 0.50 or more, moderate 0.20 or more, low 0.05 or more, and very_low
// below that. The percentile is shown, not used to classify.
type exploitPrediction struct {
	// CVE is the CVE the reading is for; the highest-probability one when the
	// advisory has several.
	CVE         string  `json:"cve"`
	Probability float64 `json:"probability"`
	Percentile  float64 `json:"percentile"`
	Tier        string  `json:"tier" enums:"very_high,high,moderate,low,very_low"`
	// ScoreDate is the feed date of the reading (YYYY-MM-DD).
	ScoreDate string `json:"score_date"`
} //@name ExploitPrediction

func newExploitPrediction(s epss.Score) *exploitPrediction {
	return &exploitPrediction{
		CVE:         s.CVE,
		Probability: s.Probability,
		Percentile:  s.Percentile,
		Tier:        string(epss.Classify(s.Probability)),
		ScoreDate:   s.ScoreDate.Format(time.DateOnly),
	}
}

// cveSubject is one advisory to resolve to CVE ids: the kurra ecosystem it was
// found in and every id it is known by (its own and its aliases).
type cveSubject struct {
	Ecosystem string
	IDs       []string
}

// osvSyncInfo is what one request learns about an OSV ecosystem's sync.
type osvSyncInfo struct {
	// Imported is true once a full import has finished. Turning the sync off
	// keeps the records, so a disabled ecosystem stays imported.
	Imported bool
	// CheckedAt is the newest of the last check, delta and full sync.
	CheckedAt time.Time
}

// osvSyncs reads OSV sync states at most once per OSV ecosystem per request.
type osvSyncs struct {
	store osv.Store
	byEco map[string]osvSyncInfo
}

func newOSVSyncs(deps Deps) *osvSyncs {
	return &osvSyncs{store: deps.OSV, byEco: map[string]osvSyncInfo{}}
}

// family reads one OSV ecosystem's state. A failed read counts as not imported.
func (s *osvSyncs) family(ctx context.Context, osvEcosystem string) osvSyncInfo {
	if info, ok := s.byEco[osvEcosystem]; ok {
		return info
	}
	var info osvSyncInfo
	state, found, err := s.store.GetSyncState(ctx, osvEcosystem)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "osv sync state lookup failed", "ecosystem", osvEcosystem, "err", err)
	case found:
		info.Imported = !state.LastFullSyncAt.IsZero()
		for _, t := range []time.Time{state.LastCheckedAt, state.LastDeltaSyncAt, state.LastFullSyncAt} {
			if t.After(info.CheckedAt) {
				info.CheckedAt = t
			}
		}
	}
	s.byEco[osvEcosystem] = info
	return info
}

// families are the OSV ecosystems that feed a kurra ecosystem, or, for a distro
// release such as "Rocky Linux:9", just that release's own.
func osvFamilies(ecosystem, release string) []string {
	if release != "" {
		base, _, _ := osv.NormalizeEcosystem(release)
		return []string{base}
	}
	return osv.OSVFamilies(ecosystem)
}

// imported reports whether any of the ecosystem's OSV families has finished its
// first full import.
func (s *osvSyncs) imported(ctx context.Context, ecosystem, release string) bool {
	if s.store == nil {
		return false
	}
	for _, f := range osvFamilies(ecosystem, release) {
		if s.family(ctx, f).Imported {
			return true
		}
	}
	return false
}

// checkedAt is the newest sync activity across the given (ecosystem, release)
// pairs, nil when none is known.
func (s *osvSyncs) checkedAt(ctx context.Context, ecosystems []osvScope) *time.Time {
	if s.store == nil {
		return nil
	}
	var newest time.Time
	for _, e := range ecosystems {
		for _, f := range osvFamilies(e.ecosystem, e.release) {
			if t := s.family(ctx, f).CheckedAt; t.After(newest) {
				newest = t
			}
		}
	}
	if newest.IsZero() {
		return nil
	}
	return &newest
}

// osvScope is a kurra ecosystem and, for a distro, its release.
type osvScope struct{ ecosystem, release string }

// resolveCVEs returns each subject's CVE ids with at most one alias lookup
// however many subjects there are.
//
// A CVE found among a subject's own ids is used as is. Only a subject with no
// CVE at all is resolved through the OSV store (GHSA to CVE), and only once its
// ecosystem's first OSV import has finished, whether or not the sync is still
// on, so an empty store never reads as "no CVE".
func resolveCVEs(ctx context.Context, deps Deps, syncs *osvSyncs, subjects []cveSubject) [][]string {
	cves := make([][]string, len(subjects))
	var unresolved []string
	needAlias := make([]bool, len(subjects))
	for i, s := range subjects {
		cves[i] = cveid.IDs("", s.IDs)
		if len(cves[i]) == 0 && deps.OSV != nil && syncs.imported(ctx, s.Ecosystem, "") {
			needAlias[i] = true
			unresolved = append(unresolved, s.IDs...)
		}
	}
	if len(unresolved) > 0 {
		aliases, err := deps.OSV.AliasesByID(ctx, dedupeStrings(unresolved))
		if err != nil {
			slog.WarnContext(ctx, "cve alias lookup failed", "err", err)
		} else {
			for i, s := range subjects {
				if !needAlias[i] {
					continue
				}
				for _, id := range s.IDs {
					cves[i] = append(cves[i], cveid.IDs("", aliases[id])...)
				}
			}
		}
	}
	return cves
}

// signals are what one response's advisories learn from the CVE-keyed tables,
// one entry per subject, in the subjects' order.
type signals struct {
	// cves are each subject's resolved CVE ids; nil when no signal is enabled.
	cves [][]string
	// epss is each subject's highest-probability reading, nil when it has none
	// or none is scored.
	epss []*exploitPrediction
	// kev is each subject's catalogue entries, most significant first; nil as a
	// whole when the catalogue is unavailable or its lookup failed.
	kev [][]kev.Entry
}

// lookupSignals resolves every subject's CVE ids once and reads each enabled
// signal from them: at most one alias lookup, one score lookup and one
// catalogue lookup however many subjects there are. A signal whose store is
// missing or fails is left empty without affecting the other.
func lookupSignals(ctx context.Context, deps Deps, syncs *osvSyncs, kv *kevView, subjects []cveSubject) signals {
	s := signals{epss: make([]*exploitPrediction, len(subjects))}
	if len(subjects) == 0 || (deps.EPSS == nil && !kv.available()) {
		return s
	}
	s.cves = resolveCVEs(ctx, deps, syncs, subjects)
	if deps.EPSS != nil {
		s.epss = predictEPSS(ctx, deps, s.cves)
	}
	s.kev = kv.lookup(ctx, s.cves)
	return s
}

// predictEPSS scores already-resolved CVE sets, one result per set.
func predictEPSS(ctx context.Context, deps Deps, cves [][]string) []*exploitPrediction {
	out := make([]*exploitPrediction, len(cves))
	var all []string
	for _, c := range cves {
		all = append(all, c...)
	}
	if len(all) == 0 {
		return out
	}
	scores, err := deps.EPSS.Lookup(ctx, dedupeStrings(all))
	if err != nil {
		slog.WarnContext(ctx, "epss: score lookup failed", "err", err)
		return out
	}
	for i, ids := range cves {
		var best *epss.Score
		for _, id := range ids {
			sc, ok := scores[id]
			if !ok {
				continue
			}
			if best == nil || sc.Probability > best.Probability || (sc.Probability == best.Probability && sc.CVE < best.CVE) {
				best = &sc
			}
		}
		if best != nil {
			out[i] = newExploitPrediction(*best)
		}
	}
	return out
}

func dedupeStrings(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// epssFreshness returns the date of the scores in use and when the sync last
// succeeded, both nil when no score has been loaded or the state cannot be read.
func epssFreshness(ctx context.Context, deps Deps) (asOf *string, syncedAt *time.Time) {
	if deps.EPSS == nil {
		return nil, nil
	}
	st, err := deps.EPSS.GetState(ctx)
	if err != nil {
		slog.WarnContext(ctx, "epss: sync state lookup failed", "err", err)
		return nil, nil
	}
	if st.ScoreDate.IsZero() {
		return nil, nil
	}
	d := st.ScoreDate.Format(time.DateOnly)
	asOf = &d
	if !st.LastSuccessAt.IsZero() {
		t := st.LastSuccessAt
		syncedAt = &t
	}
	return asOf, syncedAt
}

// knownAdvisories counts the live OSV records, nil when the store cannot.
func knownAdvisories(ctx context.Context, deps Deps) *int {
	c, ok := deps.OSV.(osv.LiveCounter)
	if !ok {
		return nil
	}
	n, err := c.CountLive(ctx)
	if err != nil {
		slog.WarnContext(ctx, "osv: live advisory count failed", "err", err)
		return nil
	}
	return &n
}

// enrichSecurityAdvisories adds EPSS readings and KEV entries to the final rows
// of the list and the freshness fields to its meta. It is one pass over the
// rows actually returned, never per scanned row: every advisory of every row
// is resolved and looked up once, so a row's worst_epss and worst_kev cover the
// advisories its truncated list leaves out. It clears each row's rawAdvisories.
func enrichSecurityAdvisories(ctx context.Context, deps Deps, rows []securityAdvisoryRow, meta *securityAdvisoryMeta) {
	meta.EPSSAsOf, meta.EPSSSyncedAt = epssFreshness(ctx, deps)
	kv := newKEVView(ctx, deps)
	meta.KEVAsOf, meta.KEVSyncedAt = kv.freshness()
	if len(rows) == 0 {
		return
	}
	syncs := newOSVSyncs(deps)
	var scopes []osvScope
	for _, r := range rows {
		if s := (osvScope{ecosystem: r.Ecosystem}); !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	meta.OSVCheckedAt = syncs.checkedAt(ctx, scopes)

	if deps.EPSS == nil && !kv.available() {
		for i := range rows {
			rows[i].rawAdvisories = nil
		}
		return
	}
	type owner struct {
		row int
		id  string
	}
	var (
		subjects []cveSubject
		owners   []owner
	)
	for i := range rows {
		for _, a := range advisory.ParseRawAdvisories(rows[i].rawAdvisories) {
			id := a.ID.String()
			subjects = append(subjects, cveSubject{Ecosystem: rows[i].Ecosystem, IDs: append([]string{id}, a.AliasIDs()...)}) //nolint:gosec // i ranges over rows
			owners = append(owners, owner{i, id})
		}
		rows[i].rawAdvisories = nil //nolint:gosec // i ranges over rows
	}
	sig := lookupSignals(ctx, deps, syncs, kv, subjects)
	// A failed catalogue lookup withdraws its freshness too.
	meta.KEVAsOf, meta.KEVSyncedAt = kv.freshness()

	byAdvisory := map[owner]*exploitPrediction{}
	perRow := make([][]*exploitPrediction, len(rows))
	kevPerRow := make([][][]kev.Entry, len(rows))
	resolved := make([]bool, len(rows))
	for k, o := range owners {
		if len(sig.cves) > k && len(sig.cves[k]) > 0 {
			resolved[o.row] = true
		}
		if sig.kev != nil {
			kevPerRow[o.row] = append(kevPerRow[o.row], sig.kev[k])
		}
		if sig.epss[k] == nil {
			continue
		}
		byAdvisory[o] = sig.epss[k]
		perRow[o.row] = append(perRow[o.row], sig.epss[k])
	}
	for i := range rows {
		rows[i].WorstEPSS = worstEPSS(perRow[i])
		for j := range rows[i].Advisories {
			rows[i].Advisories[j].EPSS = byAdvisory[owner{i, rows[i].Advisories[j].ID}] //nolint:gosec // i ranges over rows
		}
		// The row only claims a reading when the catalogue was read and at least
		// one of its advisories resolved to a CVE: otherwise "checked, none"
		// would be a stronger claim than was made.
		if sig.kev != nil && resolved[i] {
			r := summariseKEV(kevPerRow[i])
			rows[i].KEVCount, rows[i].KEVRansomware, rows[i].WorstKEV = &r.count, &r.ransomware, r.worst //nolint:gosec // i ranges over rows
		}
	}
}

// annotateVulnerabilities adds EPSS readings and freshness to a "checked"
// vulnerability status, for the one place every detail path ends. release is
// the distro release the check was scoped to, "" otherwise.
func annotateVulnerabilities(ctx context.Context, deps Deps, ecosystem, release string, st *vulnerabilityStatus) {
	if st.Status != "checked" {
		return
	}
	st.EPSSAsOf, st.EPSSSyncedAt = epssFreshness(ctx, deps)
	kv := newKEVView(ctx, deps)
	st.KEVAsOf, st.KEVSyncedAt = kv.freshness()
	syncs := newOSVSyncs(deps)
	st.OSVCheckedAt = syncs.checkedAt(ctx, []osvScope{{ecosystem, release}})
	if len(st.Advisories) == 0 {
		return
	}
	subjects := make([]cveSubject, len(st.Advisories))
	for i, a := range st.Advisories {
		subjects[i] = cveSubject{Ecosystem: ecosystem, IDs: a.ids}
	}
	sig := lookupSignals(ctx, deps, syncs, kv, subjects)
	// A failed catalogue lookup withdraws its freshness too.
	st.KEVAsOf, st.KEVSyncedAt = kv.freshness()
	for i := range st.Advisories {
		st.Advisories[i].EPSS = sig.epss[i]
		if sig.kev == nil || len(sig.kev[i]) == 0 {
			continue
		}
		entries := sig.kev[i][:min(len(sig.kev[i]), maxDetailKEV)]
		list := make([]knownExploited, len(entries))
		for j, e := range entries {
			list[j] = newKnownExploited(e)
		}
		st.Advisories[i].KEV = list
	}
}

// worstEPSS is the highest-probability reading among predictions, nil when none.
func worstEPSS(predictions []*exploitPrediction) *exploitPrediction {
	var worst *exploitPrediction
	for _, p := range predictions {
		if p != nil && (worst == nil || p.Probability > worst.Probability) {
			worst = p
		}
	}
	return worst
}
