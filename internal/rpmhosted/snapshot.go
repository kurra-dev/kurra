package rpmhosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// maxRegenerationPasses bounds how often one regeneration starts over because
// more packages were published while it ran.
const maxRegenerationPasses = 5

// regenerate brings the registry's snapshots up to its packages: while the
// newest snapshot was built at an older change counter than the registry's,
// it generates the repodata of the ready packages, writes the metadata files
// under their checksum names and records a snapshot. A registry with tenant
// signing records it as pending, anything else as the active one.
//
// It holds no lock across storage writes. Concurrent callers each build, and
// the store records one snapshot per counter value, so a caller that loses
// finds its change covered. Metadata files are content-addressed, so a loser's
// writes are harmless.
func (h *Handler) regenerate(ctx context.Context, reg registries.Registry) error {
	pending := registries.RPMSigning(reg.Settings) == registries.SigningTenant
	for range maxRegenerationPasses {
		generation, err := h.Store.Generation(ctx, reg.TenantID, reg.ID)
		if err != nil {
			return err
		}
		covered, err := h.Store.CoveredGeneration(ctx, reg.TenantID, reg.ID)
		if err != nil {
			return err
		}
		if covered >= generation {
			return nil
		}

		packages, err := h.Store.ListReady(ctx, reg.TenantID, reg.ID)
		if err != nil {
			return err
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
			BuiltGeneration: generation,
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
