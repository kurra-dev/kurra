package rpmhosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// maxRegenerationPasses bounds how often one regeneration starts over because
// more packages were published while it ran.
const maxRegenerationPasses = 5

// regenerate brings the registry's snapshots up to date (see rebuild) when
// they are behind. Callers in this process that find the same registry behind
// share one rebuild; a caller whose change the shared rebuild missed, because
// it began earlier, checks again and runs or joins the next one.
func (h *Handler) regenerate(ctx context.Context, reg registries.Registry) error {
	blocks, err := h.Gateway.HostedBlocks(ctx, auth.Principal{TenantID: reg.TenantID}, string(reg.Ecosystem), true)
	if err != nil {
		// A snapshot built without the blocklist's answer would list what it
		// refuses; the current one stays until the blocklist answers.
		slog.WarnContext(ctx, "rpm hosted regeneration deferred: the blocklist could not answer", "registry_id", reg.ID, "err", err)
		return nil
	}
	for range maxRegenerationPasses {
		if _, build, err := h.plan(ctx, reg, blocks); err != nil || !build {
			return err
		}
		err := h.rebuilds.Do(ctx, reg.ID, func(ctx context.Context) error { return h.rebuild(ctx, reg, blocks) })
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("rpm repodata still changing after %d passes", maxRegenerationPasses)
}

// repoPlan is what building the registry's next snapshot starts from.
type repoPlan struct {
	// generation is the registry's change counter.
	generation int64
	// refresh rebuilds the same packages for another answer from the
	// blocklist; afterRevision is the newest snapshot's revision.
	refresh       bool
	afterRevision int64
}

// blocksFingerprint is what a snapshot records of blocks: empty when nothing
// can be blocked.
func blocksFingerprint(blocks cache.HostedBlocks) string {
	if blocks == nil {
		return ""
	}
	return blocks.Fingerprint()
}

// plan reports whether the registry needs a new snapshot: its newest one was
// built at an older change counter than the registry's, or with another
// answer from the blocklist.
func (h *Handler) plan(ctx context.Context, reg registries.Registry, blocks cache.HostedBlocks) (repoPlan, bool, error) {
	generation, err := h.Store.Generation(ctx, reg.TenantID, reg.ID)
	if err != nil {
		return repoPlan{}, false, err
	}
	covered, err := h.Store.CoveredGeneration(ctx, reg.TenantID, reg.ID)
	if err != nil {
		return repoPlan{}, false, err
	}
	p := repoPlan{generation: generation}
	if covered < generation {
		return p, true, nil
	}
	latest, err := h.Store.RecentSnapshots(ctx, reg.TenantID, reg.ID, 1)
	if err != nil {
		return repoPlan{}, false, err
	}
	if len(latest) == 1 && latest[0].BuiltBlocks != blocksFingerprint(blocks) {
		p.refresh, p.afterRevision = true, latest[0].Revision
		return p, true, nil
	}
	return p, false, nil
}

// rebuild brings the registry's snapshots up to its packages: while the
// newest snapshot was built at an older change counter than the registry's,
// it generates the repodata of the ready packages, writes the metadata files
// under their checksum names and records a snapshot. A registry with tenant
// signing records it as pending, anything else as the active one.
//
// A package the governance blocklist refuses (blocks) is left out of the
// repodata, so dnf never selects it; its download is refused. A change to
// what is refused records a fresh snapshot of the same packages.
//
// It holds no lock across storage writes. Concurrent rebuilds (on other
// replicas) each build, and the store records one snapshot per counter value
// (or refresh), so a rebuild that loses finds its change covered. Metadata
// files are content-addressed, so a loser's writes are harmless.
func (h *Handler) rebuild(ctx context.Context, reg registries.Registry, blocks cache.HostedBlocks) error {
	pending := registries.RPMSigning(reg.Settings) == registries.SigningTenant
	for range maxRegenerationPasses {
		p, build, err := h.plan(ctx, reg, blocks)
		if err != nil || !build {
			return err
		}

		packages, err := h.Store.ListReady(ctx, reg.TenantID, reg.ID)
		if err != nil {
			return err
		}
		if blocks != nil {
			packages = slices.DeleteFunc(packages, func(pkg rpmpackage.Package) bool {
				_, blocked := blocks.Blocked(pkg.Name, versionLabel(pkg))
				return blocked
			})
		}
		files, err := generate(packages)
		if err != nil {
			return err
		}
		if err := h.writeMetadata(ctx, reg, files); err != nil {
			return err
		}

		timestamp := newestPackageTime(packages)
		_, _, err = h.Store.SaveSnapshot(ctx, reg.TenantID, reg.ID, rpmpackage.NewSnapshot{
			BuiltGeneration: p.generation,
			BuiltBlocks:     blocksFingerprint(blocks),
			Refresh:         p.refresh,
			AfterRevision:   p.afterRevision,
			Pending:         pending,
			Build: func(revision int64) ([]byte, string, error) {
				repomd, err := buildRepomdXML(revision, timestamp, files)
				if err != nil {
					return nil, "", err
				}
				sum := sha256.Sum256(repomd)
				return repomd, hex.EncodeToString(sum[:]), nil
			},
		})
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("rpm repodata still changing after %d passes", maxRegenerationPasses)
}

// newestPackageTime is the time stamped on the metadata entries of a
// repomd.xml: when its newest package was published, so the same package list
// always renders the same entries; now for an empty repository.
func newestPackageTime(packages []rpmpackage.Package) int64 {
	var newest time.Time
	for _, p := range packages {
		if p.CreatedAt.After(newest) {
			newest = p.CreatedAt
		}
	}
	if newest.IsZero() {
		return time.Now().Unix()
	}
	return newest.Unix()
}

// writeMetadata stores the generated files under the registry's prefix unless
// they are already there; their names carry their checksums.
func (h *Handler) writeMetadata(ctx context.Context, reg registries.Registry, files []metadataFile) error {
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		return err
	}
	for _, f := range files {
		key := rpmpackage.MetadataKey(reg.ID, f.Name)
		exists, err := store.Exists(ctx, key)
		if err != nil {
			return fmt.Errorf("check %s: %w", f.Name, err)
		}
		if exists {
			continue
		}
		if _, err := store.Put(ctx, key, bytes.NewReader(f.Data)); err != nil {
			return fmt.Errorf("write %s: %w", f.Name, err)
		}
	}
	return nil
}
