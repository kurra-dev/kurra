package apkhosted

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// maxRegenerationPasses bounds how often one regeneration starts over because
// more packages were listed while it ran.
const maxRegenerationPasses = 5

// regenerate brings the repository's snapshots up to its listed packages:
// while the newest snapshot was built at an older change counter than the
// repository's, it generates the index of the listed packages, writes it under
// its checksum and records a snapshot. A registry with tenant signing records
// it as pending, anything else as the active one. A repository whose packages
// were all removed gets an index with no packages.
//
// It holds no lock across storage writes. Concurrent callers each build, and
// the store records one snapshot per counter value, so a caller that loses
// finds its change covered. Index objects are content-addressed, so a loser's
// writes are harmless.
func (h *Handler) regenerate(ctx context.Context, reg registries.Registry, ref apkpackage.RepoRef) error {
	pending := registries.ApkSigning(reg.Settings) == registries.SigningTenant
	for range maxRegenerationPasses {
		repo, err := h.Store.GetRepo(ctx, reg.TenantID, reg.ID, ref)
		if errors.Is(err, apkpackage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		latest, err := h.Store.LatestSnapshot(ctx, reg.TenantID, reg.ID, ref)
		if err != nil && !errors.Is(err, apkpackage.ErrNotFound) {
			return err
		}
		if err == nil && latest.BuiltGeneration >= repo.Generation {
			return nil
		}

		listed, err := h.Store.ListListed(ctx, reg.TenantID, reg.ID, ref)
		if err != nil {
			return err
		}
		content, err := buildIndex(ref, listed)
		if err != nil {
			return err
		}
		key := apkpackage.IndexKey(reg.ID, content.sha256)
		if err := h.putObject(ctx, reg, key, content.data); err != nil {
			return err
		}
		res, err := h.Store.SaveSnapshot(ctx, reg.TenantID, reg.ID, ref, apkpackage.NewSnapshot{
			BuiltGeneration: repo.Generation,
			Pending:         pending,
			ContentSHA256:   content.sha256,
			ContentKey:      key,
			ContentSize:     int64(len(content.data)),
		})
		if err != nil {
			return err
		}
		h.deleteObsolete(ctx, reg, res.Obsolete)
	}
	return fmt.Errorf("apk index of %s still changing after %d passes", ref, maxRegenerationPasses)
}

// putObject stores a generated index object unless it is already there; its
// key carries its checksum.
func (h *Handler) putObject(ctx context.Context, reg registries.Registry, key string, data []byte) error {
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		return err
	}
	exists, err := store.Exists(ctx, key)
	if err != nil {
		return fmt.Errorf("check index object: %w", err)
	}
	if exists {
		return nil
	}
	if _, err := store.Put(ctx, key, bytes.NewReader(data)); err != nil {
		return fmt.Errorf("write index object: %w", err)
	}
	return nil
}

// readObject reads a generated index object of the registry.
func (h *Handler) readObject(ctx context.Context, reg registries.Registry, key string) ([]byte, error) {
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		return nil, err
	}
	rc, err := store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

// deleteObsolete deletes the index objects no remaining snapshot uses. A
// failure is logged: an object left behind is removed with the registry.
func (h *Handler) deleteObsolete(ctx context.Context, reg registries.Registry, keys []string) {
	if len(keys) == 0 {
		return
	}
	store, err := h.Gateway.TenantStorage(ctx, reg.TenantID)
	if err != nil {
		return
	}
	for _, key := range keys {
		if err := store.Delete(ctx, key); err != nil && !errors.Is(err, storage.ErrNotFound) {
			slog.WarnContext(ctx, "apk hosted obsolete index object not deleted", "registry_id", reg.ID, "err", err)
		}
	}
}
