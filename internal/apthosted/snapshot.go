package apthosted

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/registries"
)

// unblockedListing is what a suite lists when some packages are blocked: for
// each package and architecture, the newest version the suite lists or
// superseded that is not blocked, so a block on the newest offers the one
// before it rather than none. members is in ListListed's order, which the
// result keeps.
func unblockedListing(members []aptpackage.Listed, blocks cache.HostedBlocks) []aptpackage.Listed {
	best := map[string]int{}
	for i, m := range members {
		if _, blocked := blocks.Blocked(m.Name, m.Version); blocked {
			continue
		}
		k := m.Name + "\x00" + m.Arch
		if j, ok := best[k]; !ok || debfile.CompareVersions(m.Version, members[j].Version) > 0 {
			best[k] = i
		}
	}
	picked := make([]int, 0, len(best))
	for _, i := range best {
		picked = append(picked, i)
	}
	slices.Sort(picked)
	out := make([]aptpackage.Listed, len(picked))
	for n, i := range picked {
		out[n] = members[i]
	}
	return out
}

// maxRegenerationPasses bounds how often one regeneration starts over because
// more packages were listed while it ran.
const maxRegenerationPasses = 5

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// validity is the Valid-Until period of the registry's Release files, 0 when
// they do not expire.
func validity(reg registries.Registry) time.Duration {
	return time.Duration(registries.AptValidUntilDays(reg.Settings)) * 24 * time.Hour
}

// regenerate brings the suite's snapshots up to date (see rebuild) when they
// are behind. Callers in this process that find the same suite behind share
// one rebuild; a caller whose change the shared rebuild missed, because it
// began earlier, checks again and runs or joins the next one.
func (h *Handler) regenerate(ctx context.Context, reg registries.Registry, suite string) error {
	blocks, err := h.Gateway.HostedBlocks(ctx, auth.Principal{TenantID: reg.TenantID}, string(reg.Ecosystem), true)
	if err != nil {
		// A snapshot built without the blocklist's answer would list what it
		// refuses; the current one stays until the blocklist answers.
		slog.WarnContext(ctx, "apt hosted regeneration deferred: the blocklist could not answer", "registry_id", reg.ID, "suite", suite, "err", err)
		return nil
	}
	for range maxRegenerationPasses {
		if _, build, err := h.plan(ctx, reg, suite, blocks); err != nil || !build {
			return err
		}
		err := h.rebuilds.Do(ctx, reg.ID+"\x00"+suite, func(ctx context.Context) error {
			return h.rebuild(ctx, reg, suite, blocks)
		})
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("apt indexes of suite %s still changing after %d passes", suite, maxRegenerationPasses)
}

// suitePlan is what a rebuild of a suite starts from.
type suitePlan struct {
	state     aptpackage.Suite
	latest    aptpackage.Snapshot
	hasLatest bool
	// refresh is set when the packages are covered but the newest snapshot
	// is due for renewal.
	refresh bool
}

// blocksFingerprint is what a snapshot records of blocks: empty when nothing
// can be blocked.
func blocksFingerprint(blocks cache.HostedBlocks) string {
	if blocks == nil {
		return ""
	}
	return blocks.Fingerprint()
}

// plan reports whether the suite needs a new snapshot, and what building it
// starts from: the newest snapshot was built at an older change counter than
// the suite's or with another answer from the blocklist, or its Release file
// is due for renewal.
func (h *Handler) plan(ctx context.Context, reg registries.Registry, suite string, blocks cache.HostedBlocks) (suitePlan, bool, error) {
	state, err := h.Store.GetSuite(ctx, reg.TenantID, reg.ID, suite)
	if errors.Is(err, aptpackage.ErrNotFound) {
		return suitePlan{}, false, nil
	}
	if err != nil {
		return suitePlan{}, false, err
	}
	latest, err := h.Store.LatestSnapshot(ctx, reg.TenantID, reg.ID, suite)
	hasLatest := err == nil
	if err != nil && !errors.Is(err, aptpackage.ErrNotFound) {
		return suitePlan{}, false, err
	}
	p := suitePlan{state: state, latest: latest, hasLatest: hasLatest}
	covered := int64(-1)
	if hasLatest {
		covered = latest.BuiltGeneration
	}
	if covered >= state.Generation {
		if hasLatest && latest.BuiltBlocks != blocksFingerprint(blocks) {
			p.refresh = true
			return p, true, nil
		}
		period := validity(reg)
		if !hasLatest || period == 0 || !h.now().After(latest.Date.Add(period/2)) {
			return p, false, nil
		}
		p.refresh = true
	}
	return p, true, nil
}

// rebuild brings the suite's snapshots up to its listed packages: while the
// newest snapshot was built at an older change counter than the suite's, it
// generates the indexes of the listed packages, writes them under their
// checksums and records a snapshot with a Release file listing them. A
// registry with tenant signing records it as pending, anything else as the
// active one.
//
// A registry whose Release files expire also renews: once half the period has
// passed since the newest snapshot's Date, it records a fresh snapshot of the
// same packages with a later Date, which with tenant signing is pending until
// the tenant signs it. That is what makes the tenant keep signing.
//
// A package the governance blocklist refuses (blocks) is left out of the
// indexes, so apt never selects it; its download is refused. A change to
// what is refused records a fresh snapshot of the same packages, as a renewal
// does.
//
// It holds no lock across storage writes. Concurrent rebuilds (on other
// replicas) each build, and the store records one snapshot per counter value
// (or renewal), so a rebuild that loses finds its change covered. Index files
// are content-addressed, so a loser's writes are harmless.
func (h *Handler) rebuild(ctx context.Context, reg registries.Registry, suite string, blocks cache.HostedBlocks) error {
	pending := registries.AptSigning(reg.Settings) == registries.SigningTenant
	period := validity(reg)
	for range maxRegenerationPasses {
		p, build, err := h.plan(ctx, reg, suite, blocks)
		if err != nil || !build {
			return err
		}
		state, latest, hasLatest, refresh := p.state, p.latest, p.hasLatest, p.refresh

		var listed []aptpackage.Listed
		if blocks == nil {
			listed, err = h.Store.ListListed(ctx, reg.TenantID, reg.ID, suite)
		} else {
			var members []aptpackage.Listed
			members, err = h.Store.ListMembers(ctx, reg.TenantID, reg.ID, suite)
			listed = unblockedListing(members, blocks)
		}
		if err != nil {
			return err
		}
		archs := suiteArchitectures(listed, registries.AptArchitectures(reg.Settings))
		comps := suiteComponents(listed)
		files, err := indexFiles(listed, archs)
		if err != nil {
			return err
		}
		if err := h.writeIndexFiles(ctx, reg, files); err != nil {
			return err
		}

		origin, label := registries.AptOriginLabel(reg)
		stored := make([]aptpackage.IndexFile, len(files))
		for i, f := range files {
			stored[i] = aptpackage.IndexFile{Path: f.path, SHA256: f.sha256, SHA512: f.sha512, Size: int64(len(f.data))}
		}
		ns := aptpackage.NewSnapshot{
			BuiltGeneration: state.Generation,
			BuiltBlocks:     blocksFingerprint(blocks),
			Refresh:         refresh,
			Pending:         pending,
			Build: func(revision int64, notBefore time.Time) (aptpackage.Built, error) {
				// Each Date is later than the one before: apt keeps its cached
				// lists when it is shown an older Release.
				date := h.now().UTC().Truncate(time.Second)
				if !notBefore.IsZero() && !date.After(notBefore) {
					date = notBefore.UTC().Add(time.Second)
				}
				var validUntil *time.Time
				if period > 0 {
					t := date.Add(period)
					validUntil = &t
				}
				return aptpackage.Built{
					Release: releaseFile(origin, label, suite, archs, comps, date, validUntil, files),
					Date:    date, ValidUntil: validUntil, Files: stored,
				}, nil
			},
		}
		if hasLatest {
			ns.AfterRevision = latest.Revision
		}
		if _, _, err := h.Store.SaveSnapshot(ctx, reg.TenantID, reg.ID, suite, ns); err != nil {
			return err
		}
	}
	return fmt.Errorf("apt indexes of suite %s still changing after %d passes", suite, maxRegenerationPasses)
}

// writeIndexFiles stores the generated files under the registry's prefix
// unless they are already there; their keys carry their checksums.
func (h *Handler) writeIndexFiles(ctx context.Context, reg registries.Registry, files []indexFile) error {
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		return err
	}
	for _, f := range files {
		key := aptpackage.IndexKey(reg.ID, f.sha256)
		exists, err := store.Exists(ctx, key)
		if err != nil {
			return fmt.Errorf("check %s: %w", f.path, err)
		}
		if exists {
			continue
		}
		if _, err := store.Put(ctx, key, bytes.NewReader(f.data)); err != nil {
			return fmt.Errorf("write %s: %w", f.path, err)
		}
	}
	return nil
}
