package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

func lockProviderByID(ctx context.Context, tx bun.Tx, id string, row *dbProvider) error {
	err := tx.NewSelect().Model(row).Where("id = ?", id).For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return terraformpackage.ErrNotFound
	}
	return err
}

// providerVersionRow locks the non-pending row of the provider that holds the
// version spelled version. ok is false when version is not a semantic version
// or the provider has no such row.
func providerVersionRow(ctx context.Context, tx bun.Tx, providerID, version string) (row dbProviderVersion, ok bool, err error) {
	key, perr := terraformpackage.VersionKey(version)
	if perr != nil {
		return row, false, nil
	}
	err = tx.NewSelect().Model(&row).
		Where("provider_id = ?", providerID).
		Where("version_key = ?", key).
		Where("state <> ?", terraformpackage.StatePending).
		For("UPDATE").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, err
}

func touchProvider(ctx context.Context, tx bun.Tx, prov *dbProvider) error {
	_, err := tx.NewUpdate().Model(prov).Set("updated_at = now()").Where("id = ?", prov.ID).Returning("*").Exec(ctx)
	return err
}

// one and many return the provider and its versions with their platform
// packages, as a call's result.
func (s *ProviderStore) one(ctx context.Context, prov dbProvider, row dbProviderVersion) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	versions, err := s.withPackages(ctx, []dbProviderVersion{row})
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	return prov.toDomain(), versions[0], nil
}

func (s *ProviderStore) many(ctx context.Context, prov dbProvider, rows []dbProviderVersion) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	versions, err := s.withPackages(ctx, rows)
	if err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	return prov.toDomain(), versions, nil
}

// removeProviderTx removes the ready row v and writes its removed tombstone in
// the same transaction. The caller holds the provider lock.
func removeProviderTx(ctx context.Context, tx bun.Tx, prov dbProvider, v *dbProviderVersion, by, reason string) error {
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", terraformpackage.StateRemoved).
		Set("removed_at = now()").
		Set("removed_by = ?", by).
		Where("id = ?", v.ID).
		Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, prov.TenantID, prov.RegistryID, registries.Terraform,
		terraformpackage.ProviderName(prov.Namespace, prov.Type), v.VersionKey, tombstones.KindRemoved, reason, by)
	return err
}

func (s *ProviderStore) RemoveProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ, version, by, reason string) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	var prov dbProvider
	var out dbProviderVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &prov); err != nil {
			return err
		}
		row, ok, err := providerVersionRow(ctx, tx, prov.ID, version)
		if err != nil {
			return err
		}
		if !ok || row.State != terraformpackage.StateReady {
			return terraformpackage.ErrNotFound
		}
		if err := removeProviderTx(ctx, tx, prov, &row, by, reason); err != nil {
			return err
		}
		out = row
		return touchProvider(ctx, tx, &prov)
	})
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	return s.one(ctx, prov, out)
}

func (s *ProviderStore) RemoveProvider(ctx context.Context, tenantID, registryID, namespace, typ, by, reason string) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	var prov dbProvider
	var out []dbProviderVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out = nil
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &prov); err != nil {
			return err
		}
		var rows []dbProviderVersion
		if err := tx.NewSelect().Model(&rows).
			Where("provider_id = ?", prov.ID).
			Where("state = ?", terraformpackage.StateReady).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		if len(rows) == 0 {
			return terraformpackage.ErrNotFound
		}
		for i := range rows {
			if err := removeProviderTx(ctx, tx, prov, &rows[i], by, reason); err != nil {
				return err
			}
		}
		out = rows
		return touchProvider(ctx, tx, &prov)
	})
	if err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	return s.many(ctx, prov, out)
}

func (s *ProviderStore) RestoreProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ, version string, notBefore time.Time) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	var prov dbProvider
	var out dbProviderVersion
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &prov); err != nil {
			return err
		}
		row, ok, err := providerVersionRow(ctx, tx, prov.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return terraformpackage.ErrNotFound
		}
		switch row.State {
		case terraformpackage.StateReady:
			return terraformpackage.ErrNotRemoved
		case terraformpackage.StatePurged:
			return terraformpackage.ErrPurged
		}
		if row.RemovedAt != nil && !row.RemovedAt.After(notBefore) {
			return terraformpackage.ErrRetentionEnded
		}
		if _, err := tx.NewUpdate().Model((*dbProviderVersion)(nil)).
			Set("state = ?", terraformpackage.StateReady).
			Set("removed_at = NULL").
			Set("removed_by = ''").
			Where("id = ?", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tombstonespg.ClearRemoved(ctx, tx, tenantID, registryID, registries.Terraform,
			terraformpackage.ProviderName(prov.Namespace, prov.Type), row.VersionKey); err != nil {
			return err
		}
		// Read the row back: a NULL does not reset a pointer already set on row.
		if err := tx.NewSelect().Model(&out).Where("id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		return touchProvider(ctx, tx, &prov)
	})
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	return s.one(ctx, prov, out)
}

// purgeProviderTx marks the removed row v purged and upgrades its tombstone,
// or leaves a purged row as it is. The caller holds the provider lock.
func purgeProviderTx(ctx context.Context, tx bun.Tx, prov dbProvider, v *dbProviderVersion, by string) error {
	if v.State == terraformpackage.StatePurged {
		return nil
	}
	if _, err := tx.NewUpdate().Model(v).
		Set("state = ?", terraformpackage.StatePurged).
		Where("id = ?", v.ID).Returning("*").Exec(ctx); err != nil {
		return err
	}
	_, _, err := tombstonespg.Add(ctx, tx, prov.TenantID, prov.RegistryID, registries.Terraform,
		terraformpackage.ProviderName(prov.Namespace, prov.Type), v.VersionKey, tombstones.KindPurged, "purged", by)
	return err
}

// providerDigests lists every object digest of the versions: the SHA256SUMS
// file, its signature and each platform zip.
func (s *ProviderStore) providerDigests(ctx context.Context, rows []dbProviderVersion) ([]string, error) {
	versions, err := s.withPackages(ctx, rows)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, v := range versions {
		out = append(out, v.ShasumsDigest, v.SignatureDigest)
		for _, p := range v.Packages {
			out = append(out, p.SHA256)
		}
	}
	return out, nil
}

func (s *ProviderStore) PurgeProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	var affected dbProviderVersion
	var prov dbProvider
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &prov); err != nil {
			return err
		}
		row, ok, err := providerVersionRow(ctx, tx, prov.ID, version)
		if err != nil {
			return err
		}
		if !ok {
			return terraformpackage.ErrNotFound
		}
		if row.State == terraformpackage.StateReady {
			return terraformpackage.ErrNotRemoved
		}
		if err := purgeProviderTx(ctx, tx, prov, &row, by); err != nil {
			return err
		}
		affected = row
		return nil
	})
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	p, out, err := s.one(ctx, prov, affected)
	if err != nil {
		return p, out, err
	}
	digests, err := s.providerDigests(ctx, []dbProviderVersion{affected})
	if err != nil {
		return p, out, err
	}
	return p, out, deleteContent(ctx, s.db, registryID, digests, deleteBlobs)
}

func (s *ProviderStore) PurgeProvider(ctx context.Context, tenantID, registryID, namespace, typ, by string, deleteBlobs func(ctx context.Context, keys []string) error) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	var affected []dbProviderVersion
	var prov dbProvider
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		affected = nil
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &prov); err != nil {
			return err
		}
		var rows []dbProviderVersion
		if err := tx.NewSelect().Model(&rows).
			Where("provider_id = ?", prov.ID).
			Where("state <> ?", terraformpackage.StatePending).
			Order("created_at", "id").
			For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		for _, r := range rows {
			if r.State == terraformpackage.StateReady {
				return terraformpackage.ErrNotRemoved
			}
		}
		if len(rows) == 0 {
			return terraformpackage.ErrNotFound
		}
		for i := range rows {
			if err := purgeProviderTx(ctx, tx, prov, &rows[i], by); err != nil {
				return err
			}
		}
		affected = rows
		return nil
	})
	if err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	p, out, err := s.many(ctx, prov, affected)
	if err != nil {
		return p, out, err
	}
	digests, err := s.providerDigests(ctx, affected)
	if err != nil {
		return p, out, err
	}
	return p, out, deleteContent(ctx, s.db, registryID, digests, deleteBlobs)
}

func (s *ProviderStore) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]terraformpackage.PendingClaim, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		TenantID   string    `bun:"tenant_id"`
		RegistryID string    `bun:"registry_id"`
		Namespace  string    `bun:"namespace"`
		Type       string    `bun:"type"`
		Version    string    `bun:"version"`
		Since      time.Time `bun:"pending_since"`
	}
	err := s.db.NewRaw(`SELECT v.id, v.tenant_id, v.registry_id, p.namespace, p.type, v.version, v.pending_since
		FROM terraform_provider_versions v JOIN terraform_providers p ON p.id = v.provider_id
		WHERE v.state = 'pending' AND v.pending_since < ?
		ORDER BY v.pending_since LIMIT ?`, cutoff, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]terraformpackage.PendingClaim, len(rows))
	for i, r := range rows {
		out[i] = terraformpackage.PendingClaim{ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID,
			Name: terraformpackage.ProviderName(r.Namespace, r.Type), Version: r.Version, Since: r.Since}
	}
	return out, nil
}

func (s *ProviderStore) ReapPending(ctx context.Context, claim terraformpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error) {
	reaped := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		reaped = false
		if err := lockBlobs(ctx, tx, claim.RegistryID, true); err != nil {
			return err
		}
		var providerID string
		err := tx.NewSelect().Model((*dbProviderVersion)(nil)).Column("provider_id").
			Where("id = ?", claim.ID).Where("tenant_id = ?", claim.TenantID).Scan(ctx, &providerID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var prov dbProvider
		if err := lockProviderByID(ctx, tx, providerID, &prov); err != nil {
			if errors.Is(err, terraformpackage.ErrNotFound) {
				return nil
			}
			return err
		}
		var row dbProviderVersion
		err = tx.NewSelect().Model(&row).
			Where("id = ?", claim.ID).
			Where("state = ?", terraformpackage.StatePending).
			Where("pending_since < ?", cutoff).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The platform rows go with the version row, so read the digests first.
		digests := []string{row.ShasumsDigest, row.SignatureDigest}
		var pkgs []dbProviderPackage
		if err := tx.NewSelect().Model(&pkgs).Where("version_id = ?", row.ID).Scan(ctx); err != nil {
			return err
		}
		for _, p := range pkgs {
			digests = append(digests, p.SHA256)
		}
		if err := deleteProviderClaim(ctx, tx, row); err != nil {
			return err
		}
		keys, err := unreferencedKeys(ctx, tx, row.RegistryID, digests)
		if err != nil {
			return err
		}
		if len(keys) > 0 && deleteBlobs != nil {
			if err := deleteBlobs(ctx, keys); err != nil {
				return err
			}
		}
		reaped = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return reaped, nil
}

func (s *ProviderStore) AllVersionsPurged(ctx context.Context, tenantID, namespace, typ string) (bool, error) {
	var left bool
	err := s.db.NewRaw(`SELECT EXISTS (
			SELECT 1 FROM terraform_provider_versions v
			JOIN terraform_providers p ON p.id = v.provider_id
			WHERE p.tenant_id = ? AND p.namespace = ? AND p.type = ? AND v.state <> 'purged')`,
		tenantID, namespace, typ).Scan(ctx, &left)
	return !left, err
}
