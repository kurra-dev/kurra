package apkhosted

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// maxRegenerationPasses bounds how often one regeneration starts over because
// more packages were listed while it ran.
const maxRegenerationPasses = 5

// regenerate brings the repository's snapshots up to date (see rebuild) when
// they are behind. Callers in this process that find the same repository
// behind share one rebuild; a caller whose change the shared rebuild missed,
// because it began earlier, checks again and runs or joins the next one.
func (h *Handler) regenerate(ctx context.Context, reg registries.Registry, ref apkpackage.RepoRef) error {
	blocks, err := h.Gateway.HostedBlocks(ctx, auth.Principal{TenantID: reg.TenantID}, string(reg.Ecosystem), true)
	if err != nil {
		// A snapshot built without the blocklist's answer would list what it
		// refuses; the current one stays until the blocklist answers.
		slog.WarnContext(ctx, "apk hosted regeneration deferred: the blocklist could not answer", "registry_id", reg.ID, "repository", ref.String(), "err", err)
		return nil
	}
	for range maxRegenerationPasses {
		if _, build, err := h.plan(ctx, reg, ref, blocks); err != nil || !build {
			return err
		}
		err := h.rebuilds.Do(ctx, reg.ID+"\x00"+ref.String(), func(ctx context.Context) error {
			return h.rebuild(ctx, reg, ref, blocks)
		})
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("apk index of %s still changing after %d passes", ref, maxRegenerationPasses)
}

// repoPlan is what a rebuild of a repository starts from.
type repoPlan struct {
	generation int64
	latest     apkpackage.Snapshot
	hasLatest  bool
	// refresh is set when the packages are covered but the newest snapshot
	// was built with another answer from the blocklist.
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

// plan reports whether the repository needs a new snapshot, and what building
// it starts from: the newest snapshot was built at an older change counter
// than the repository's or with another answer from the blocklist. False for
// an unknown repository.
func (h *Handler) plan(ctx context.Context, reg registries.Registry, ref apkpackage.RepoRef, blocks cache.HostedBlocks) (repoPlan, bool, error) {
	repo, err := h.Store.GetRepo(ctx, reg.TenantID, reg.ID, ref)
	if errors.Is(err, apkpackage.ErrNotFound) {
		return repoPlan{}, false, nil
	}
	if err != nil {
		return repoPlan{}, false, err
	}
	latest, err := h.Store.LatestSnapshot(ctx, reg.TenantID, reg.ID, ref)
	hasLatest := err == nil
	if err != nil && !errors.Is(err, apkpackage.ErrNotFound) {
		return repoPlan{}, false, err
	}
	p := repoPlan{generation: repo.Generation, latest: latest, hasLatest: hasLatest}
	if hasLatest && latest.BuiltGeneration >= repo.Generation {
		if latest.BuiltBlocks == blocksFingerprint(blocks) {
			return p, false, nil
		}
		p.refresh = true
	}
	return p, true, nil
}

// rebuild brings the repository's snapshots up to its listed packages: while
// the newest snapshot was built at an older change counter than the
// repository's, it generates the index of the listed packages, writes it under
// its checksum and records a snapshot. A registry with tenant signing records
// it as pending, anything else as the active one. A repository whose packages
// were all removed gets an index with no packages.
//
// A package the governance blocklist refuses (blocks) is left out of the
// index, so apk never selects it; its download is refused. A change to what
// is refused records a fresh snapshot of the same packages.
//
// It holds no lock across storage writes. Concurrent rebuilds (on other
// replicas) each build, and the store records one snapshot per counter value
// (or refresh), so a rebuild that loses finds its change covered. Index
// objects are content-addressed, so a loser's writes are harmless.
func (h *Handler) rebuild(ctx context.Context, reg registries.Registry, ref apkpackage.RepoRef, blocks cache.HostedBlocks) error {
	pending := registries.ApkSigning(reg.Settings) == registries.SigningTenant
	for range maxRegenerationPasses {
		p, build, err := h.plan(ctx, reg, ref, blocks)
		if err != nil || !build {
			return err
		}

		listed, err := h.Store.ListListed(ctx, reg.TenantID, reg.ID, ref)
		if err != nil {
			return err
		}
		if blocks != nil {
			// The same name and version the package download is judged by.
			listed = slices.DeleteFunc(listed, func(pkg apkpackage.Package) bool {
				_, blocked := blocks.Blocked(pkg.Name, pkg.Version)
				return blocked
			})
		}
		content, err := buildIndex(ref, listed)
		if err != nil {
			return err
		}
		key := apkpackage.IndexKey(reg.ID, content.sha256)
		if err := h.putObject(ctx, reg, key, content.data); err != nil {
			return err
		}
		ns := apkpackage.NewSnapshot{
			BuiltGeneration: p.generation,
			BuiltBlocks:     blocksFingerprint(blocks),
			Refresh:         p.refresh,
			Pending:         pending,
			ContentSHA256:   content.sha256,
			ContentKey:      key,
			ContentSize:     int64(len(content.data)),
		}
		if p.hasLatest {
			ns.AfterRevision = p.latest.Revision
		}
		res, err := h.Store.SaveSnapshot(ctx, reg.TenantID, reg.ID, ref, ns)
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
