package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// lockBlobs takes the registry's content lock for the rest of tx. An upload's
// claim takes it shared, so claims never wait for each other; a purge or reap
// takes it exclusive while it decides which objects nothing references and
// deletes them. A claim therefore either committed before that decision, and
// keeps its content, or comes after the delete and writes its content after
// it. Modules and providers share the lock because they share the registry's
// content-addressed objects.
func lockBlobs(ctx context.Context, tx bun.Tx, registryID string, exclusive bool) error {
	fn := "pg_advisory_xact_lock_shared"
	if exclusive {
		fn = "pg_advisory_xact_lock"
	}
	_, err := tx.NewRaw("SELECT "+fn+"(hashtextextended(?, 0))", "terraform-blobs/"+registryID).Exec(ctx)
	return err
}

// referenced reports whether a module archive, a provider zip, a SHA256SUMS
// file or a signature with the digest is still held by a version row of the
// registry. Purged rows do not count: their content is gone or going.
func referenced(ctx context.Context, tx bun.Tx, registryID, digest string) (bool, error) {
	var found bool
	err := tx.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM terraform_module_package_versions
				WHERE registry_id = ? AND state <> 'purged' AND content_digest = ?
			UNION ALL
			SELECT 1 FROM terraform_provider_versions
				WHERE registry_id = ? AND state <> 'purged' AND (shasums_digest = ? OR signature_digest = ?)
			UNION ALL
			SELECT 1 FROM terraform_provider_packages k
				JOIN terraform_provider_versions v ON v.id = k.version_id
				WHERE k.registry_id = ? AND v.state <> 'purged' AND k.sha256 = ?
		)`, registryID, digest, registryID, digest, digest, registryID, digest).Scan(ctx, &found)
	return found, err
}

// unreferencedKeys returns the object keys of the digests that no version row
// of the registry still references.
func unreferencedKeys(ctx context.Context, tx bun.Tx, registryID string, digests []string) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	for _, d := range digests {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		held, err := referenced(ctx, tx, registryID, d)
		if err != nil {
			return nil, err
		}
		if !held {
			keys = append(keys, terraformpackage.BlobKey(registryID, d))
		}
	}
	return keys, nil
}

// deleteContent deletes the objects of digests that nothing references, under
// the exclusive content lock.
func deleteContent(ctx context.Context, database *bun.DB, registryID string, digests []string, deleteBlobs func(ctx context.Context, keys []string) error) error {
	if len(digests) == 0 || deleteBlobs == nil {
		return nil
	}
	return database.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, true); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, registryID, digests)
		if err != nil || len(keys) == 0 {
			return err
		}
		return deleteBlobs(ctx, keys)
	})
}
