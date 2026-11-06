package advisory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/osv"
)

// OSVIndexedEcosystems are the ecosystems whose cached versions are matched
// against ingested OSV data. npm is absent: its advisories come from npm's
// own advisory API. The slice is sorted, which fixes the order the indexer
// visits them and joins their errors in.
var OSVIndexedEcosystems = func() []string {
	var out []string
	for _, d := range ecosystem.Descriptors() {
		if d.OSVIndexed {
			out = append(out, string(d.ID))
		}
	}
	slices.Sort(out)
	return out
}()

// OSVIndexArgs is the payload of the periodic job that indexes OSV
// advisories against every cached version.
type OSVIndexArgs struct{}

func (OSVIndexArgs) Kind() string { return "advisory.osv_index" }

func (OSVIndexArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// OSVIndexer writes one Store row per cached (ecosystem, name, version)
// that an OSV advisory affects, and removes rows for versions no longer
// affected. An ecosystem whose OSV sync has not completed is skipped, so
// its existing rows stay until real data replaces them.
type OSVIndexer struct {
	Reader catalog.Reader
	OSV    osv.Store
	Store  Store
	Logger *slog.Logger
	Now    func() time.Time
}

// Run indexes every OSVIndexedEcosystems entry. One ecosystem's failure
// doesn't stop the others; the errors are joined.
func (x *OSVIndexer) Run(ctx context.Context) error {
	var errs []error
	for _, ecosystem := range OSVIndexedEcosystems {
		// An ecosystem with several OSV families (rpm) is indexed once any
		// of them has synced: a release is only matched against its own.
		synced := false
		for _, family := range osv.OSVFamilies(ecosystem) {
			state, found, err := x.OSV.GetSyncState(ctx, family)
			if err != nil {
				errs = append(errs, fmt.Errorf("advisory: osv index %s: sync state: %w", ecosystem, err))
				continue
			}
			if found && state.Enabled && !state.LastFullSyncAt.IsZero() {
				synced = true
			}
		}
		if !synced {
			continue
		}
		if err := x.indexEcosystem(ctx, ecosystem); err != nil {
			errs = append(errs, fmt.Errorf("advisory: osv index %s: %w", ecosystem, err))
		}
	}
	return errors.Join(errs...)
}

func (x *OSVIndexer) indexEcosystem(ctx context.Context, ecosystem string) error {
	if IsDistro(ecosystem) {
		lister, ok := x.Reader.(catalog.DistroVersionLister)
		if !ok {
			return fmt.Errorf("catalog reader cannot list %s versions with their releases", ecosystem)
		}
		return x.indexDistroEcosystem(ctx, ecosystem, lister)
	}
	var (
		cursor   string
		name     string
		versions []string
	)
	for {
		page, err := x.Reader.ListDistinctVersions(ctx, ecosystem, catalog.DistinctVersionFilter{Cursor: cursor, Limit: sweepPageSize})
		if err != nil {
			return fmt.Errorf("list distinct versions (cursor=%q): %w", cursor, err)
		}
		// Pages are ordered by name, so one name's versions are contiguous
		// and may continue on the next page.
		for _, v := range page.Versions {
			if v.Name != name && len(versions) > 0 {
				x.indexPackage(ctx, ecosystem, name, versions)
				versions = versions[:0]
			}
			name = v.Name
			versions = append(versions, v.Version)
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if len(versions) > 0 {
		x.indexPackage(ctx, ecosystem, name, versions)
	}
	return nil
}

// indexPackage looks the package up once and evaluates each version.
// Failures are logged, never returned: one package must not stop the walk.
func (x *OSVIndexer) indexPackage(ctx context.Context, ecosystem, name string, versions []string) {
	records, err := x.OSV.FindAffecting(ctx, ecosystem, name)
	if err != nil {
		x.logger().ErrorContext(ctx, "advisory: osv index find affecting", "ecosystem", ecosystem, "name", name, "err", err)
		return
	}
	now := time.Now
	if x.Now != nil {
		now = x.Now
	}
	var clean []string
	for _, version := range versions {
		var matched []osvAdvisory
		for _, rec := range records {
			if affected, ok := osv.Affects(ecosystem, version, rec.Affected); ok && affected {
				matched = append(matched, advisoryFromOSV(rec))
			}
		}
		if len(matched) == 0 {
			clean = append(clean, version)
			continue
		}
		raw, err := json.Marshal(matched)
		if err != nil {
			continue
		}
		if err := x.Store.Set(ctx, ecosystem, name, version, raw, now()); err != nil {
			x.logger().ErrorContext(ctx, "advisory: osv index write", "ecosystem", ecosystem, "name", name, "version", version, "err", err)
		}
	}
	if len(clean) > 0 {
		if err := x.Store.Delete(ctx, ecosystem, name, clean); err != nil {
			x.logger().ErrorContext(ctx, "advisory: osv index clear", "ecosystem", ecosystem, "name", name, "err", err)
		}
	}
}

func (x *OSVIndexer) logger() *slog.Logger {
	if x.Logger != nil {
		return x.Logger
	}
	return slog.Default()
}

// osvAdvisory is an OSV record in the advisory array shape RawAdvisory
// reads.
type osvAdvisory struct {
	ID                 string   `json:"id"`
	URL                string   `json:"url"`
	Title              string   `json:"title"`
	Severity           string   `json:"severity"`
	VulnerableVersions string   `json:"vulnerable_versions,omitempty"`
	PatchedVersions    string   `json:"patched_versions,omitempty"`
	CVSS               *osvCVSS `json:"cvss,omitempty"`
	Aliases            []string `json:"aliases,omitempty"`
	Upstream           []string `json:"upstream,omitempty"`
	Published          string   `json:"published,omitempty"`
	Modified           string   `json:"modified,omitempty"`
}

type osvCVSS struct {
	VectorString string `json:"vectorString"`
}

func advisoryFromOSV(rec osv.AffectedRecord) osvAdvisory {
	a := osvAdvisory{
		ID:                 rec.VulnerabilityID,
		URL:                osv.VulnerabilityURL(rec),
		Title:              rec.Summary,
		Severity:           osv.SeverityLabel(rec.Severity),
		VulnerableVersions: vulnerableRange(rec.Affected),
		PatchedVersions:    patchedRange(rec.Affected),
		Aliases:            rec.Aliases,
		Upstream:           rec.Upstream,
	}
	if a.Title == "" {
		a.Title = rec.VulnerabilityID
	}
	for _, s := range rec.Severity {
		if strings.HasPrefix(s.Score, "CVSS:") {
			a.CVSS = &osvCVSS{VectorString: s.Score}
			break
		}
	}
	if !rec.Published.IsZero() {
		a.Published = rec.Published.UTC().Format(time.RFC3339)
	}
	if !rec.Modified.IsZero() {
		a.Modified = rec.Modified.UTC().Format(time.RFC3339)
	}
	return a
}

// vulnerableRange renders the affected ranges as ">=1.0.0 <1.2.3" spans
// joined by " || "; "" when there are none to describe.
func vulnerableRange(aff osv.Affected) string {
	var spans []string
	for _, r := range aff.Ranges {
		if r.Type == "GIT" {
			continue
		}
		var lower string
		for _, e := range r.Events {
			switch {
			case e.Introduced != "":
				lower = e.Introduced
			case e.Fixed != "":
				spans = append(spans, span(lower, "<"+e.Fixed))
				lower = ""
			case e.LastAffected != "":
				spans = append(spans, span(lower, "<="+e.LastAffected))
				lower = ""
			case e.Limit != "":
				spans = append(spans, span(lower, "<"+e.Limit))
				lower = ""
			}
		}
		if lower != "" {
			spans = append(spans, span(lower, ""))
		}
	}
	return strings.Join(spans, " || ")
}

func span(lower, upper string) string {
	if lower == "0" {
		lower = ""
	}
	if lower != "" {
		lower = ">=" + lower
	}
	switch {
	case lower == "" && upper == "":
		return "*"
	case lower == "":
		return upper
	case upper == "":
		return lower
	}
	return lower + " " + upper
}

// patchedRange lists the versions that fix the advisory as ">=x" spans.
func patchedRange(aff osv.Affected) string {
	var fixed []string
	for _, r := range aff.Ranges {
		if r.Type == "GIT" {
			continue
		}
		for _, e := range r.Events {
			if e.Fixed != "" {
				fixed = append(fixed, ">="+e.Fixed)
			}
		}
	}
	return strings.Join(fixed, " || ")
}

// OSVIndexWorker runs OSVIndexer as a periodic job.
type OSVIndexWorker struct {
	river.WorkerDefaults[OSVIndexArgs]
	Indexer *OSVIndexer
}

func (w *OSVIndexWorker) Work(ctx context.Context, _ *river.Job[OSVIndexArgs]) error {
	return w.Indexer.Run(ctx)
}

// Timeout leaves room for a large catalog; River's default is one minute.
func (w *OSVIndexWorker) Timeout(*river.Job[OSVIndexArgs]) time.Duration {
	return 30 * time.Minute
}

// maxSourceRecordCache bounds the per-run memory of advisories by source
// package, so one source's binary packages are looked up once.
const maxSourceRecordCache = 512

// indexDistroEcosystem is indexEcosystem for a distro. Advisories are filed
// against the source package and apply to one release, so each cached version
// is matched by its source package against the releases of the mirrors that
// cache it. A version no mirror has a release for is left as it is: it cannot
// be judged, and silence there is not a clean result.
func (x *OSVIndexer) indexDistroEcosystem(ctx context.Context, ecosystem string, lister catalog.DistroVersionLister) error {
	records := map[string][]osv.AffectedRecord{}
	var cursor string
	for {
		page, err := lister.ListDistinctDistroVersions(ctx, ecosystem, catalog.DistinctVersionFilter{Cursor: cursor, Limit: sweepPageSize})
		if err != nil {
			return fmt.Errorf("list distinct versions (cursor=%q): %w", cursor, err)
		}
		for _, v := range page.Versions {
			x.indexDistroVersion(ctx, ecosystem, v, records)
		}
		if !page.HasMore {
			return nil
		}
		cursor = page.NextCursor
	}
}

func (x *OSVIndexer) indexDistroVersion(ctx context.Context, ecosystem string, v catalog.DistroVersion, records map[string][]osv.AffectedRecord) {
	releases := Releases(ecosystem, v)
	if len(releases) == 0 {
		return
	}
	source := SourceName(ecosystem, v.Name, v.SourceName, v.SamplePath)
	recs, cached := records[source]
	if !cached {
		var err error
		if recs, err = x.OSV.FindAffecting(ctx, ecosystem, source); err != nil {
			x.logger().ErrorContext(ctx, "advisory: osv index find affecting", "ecosystem", ecosystem, "name", source, "err", err)
			return
		}
		if len(records) >= maxSourceRecordCache {
			clear(records)
		}
		records[source] = recs
	}

	var matched []osvAdvisory
	seen := map[string]bool{}
	undecided := false
	for _, release := range releases {
		for _, rec := range recs {
			if seen[rec.VulnerabilityID] {
				continue
			}
			affected, ok := AffectsDistro(ecosystem, release, v.Version, rec.Affected)
			if !ok {
				undecided = true
			} else if affected {
				seen[rec.VulnerabilityID] = true
				matched = append(matched, advisoryFromOSV(rec))
			}
		}
	}

	now := time.Now
	if x.Now != nil {
		now = x.Now
	}
	if len(matched) == 0 && undecided {
		// A record that could not be evaluated is not a clean result: leave
		// what is stored as it is.
		return
	}
	if len(matched) == 0 {
		if err := x.Store.Delete(ctx, ecosystem, v.Name, []string{v.Version}); err != nil {
			x.logger().ErrorContext(ctx, "advisory: osv index clear", "ecosystem", ecosystem, "name", v.Name, "err", err)
		}
		return
	}
	raw, err := json.Marshal(matched)
	if err != nil {
		return
	}
	if err := x.Store.Set(ctx, ecosystem, v.Name, v.Version, raw, now()); err != nil {
		x.logger().ErrorContext(ctx, "advisory: osv index write", "ecosystem", ecosystem, "name", v.Name, "version", v.Version, "err", err)
	}
}
