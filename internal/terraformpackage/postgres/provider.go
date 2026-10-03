package postgres

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type dbProvider struct {
	bun.BaseModel `bun:"table:terraform_providers,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	RegistryID string    `bun:"registry_id,notnull"`
	Namespace  string    `bun:"namespace,notnull"`
	Type       string    `bun:"type,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbProvider) toDomain() terraformpackage.Provider {
	return terraformpackage.Provider{
		ID: p.ID, TenantID: p.TenantID, RegistryID: p.RegistryID,
		Namespace: p.Namespace, Type: p.Type, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

type dbProviderVersion struct {
	bun.BaseModel `bun:"table:terraform_provider_versions,alias:v"`

	ID              string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID        string     `bun:"tenant_id,notnull"`
	RegistryID      string     `bun:"registry_id,notnull"`
	ProviderID      string     `bun:"provider_id,notnull"`
	Version         string     `bun:"version,notnull"`
	VersionKey      string     `bun:"version_key,notnull"`
	Protocols       []string   `bun:"protocols,array,notnull"`
	ShasumsDigest   string     `bun:"shasums_digest,notnull"`
	ShasumsSize     int64      `bun:"shasums_size,notnull"`
	SignatureDigest string     `bun:"signature_digest,notnull"`
	SigningKeyID    string     `bun:"signing_key_id,type:uuid,notnull"`
	PublishedBy     string     `bun:"published_by,notnull"`
	State           string     `bun:"state,notnull,default:'ready'"`
	PendingSince    *time.Time `bun:"pending_since"`
	RemovedAt       *time.Time `bun:"removed_at"`
	RemovedBy       string     `bun:"removed_by,notnull"`
	CreatedAt       time.Time  `bun:"created_at,notnull,default:now()"`
	PublishedAt     time.Time  `bun:"published_at,notnull,default:now()"`
}

func (v dbProviderVersion) toDomain() terraformpackage.ProviderVersion {
	return terraformpackage.ProviderVersion{
		ID: v.ID, Version: v.Version, VersionKey: v.VersionKey, Protocols: v.Protocols,
		ShasumsDigest: v.ShasumsDigest, ShasumsSize: v.ShasumsSize, SignatureDigest: v.SignatureDigest,
		SigningKeyID: v.SigningKeyID, PublishedBy: v.PublishedBy,
		State: v.State, PendingSince: v.PendingSince, RemovedAt: v.RemovedAt, RemovedBy: v.RemovedBy,
		CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt,
	}
}

type dbProviderPackage struct {
	bun.BaseModel `bun:"table:terraform_provider_packages,alias:k"`

	ID         string `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string `bun:"tenant_id,notnull"`
	RegistryID string `bun:"registry_id,notnull"`
	VersionID  string `bun:"version_id,notnull"`
	OS         string `bun:"os,notnull"`
	Arch       string `bun:"arch,notnull"`
	Filename   string `bun:"filename,notnull"`
	SHA256     string `bun:"sha256,notnull"`
	SizeBytes  int64  `bun:"size_bytes,notnull"`
}

func (p dbProviderPackage) toDomain() terraformpackage.ProviderPackage {
	return terraformpackage.ProviderPackage{OS: p.OS, Arch: p.Arch, Filename: p.Filename, SHA256: p.SHA256, SizeBytes: p.SizeBytes}
}

// ProviderStore implements terraformpackage.ProviderStore.
type ProviderStore struct {
	db *bun.DB
}

// NewProviders wraps an already-connected, already-migrated database.
func NewProviders(database *bun.DB) *ProviderStore {
	return &ProviderStore{db: database}
}

func (s *ProviderStore) getProviderRow(ctx context.Context, tenantID, registryID, namespace, typ string) (*dbProvider, error) {
	row := new(dbProvider)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("namespace = ?", namespace).
		Where("type = ?", typ).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, terraformpackage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func lockProvider(ctx context.Context, tx bun.Tx, tenantID, registryID, namespace, typ string, row *dbProvider) error {
	err := tx.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Where("namespace = ?", namespace).
		Where("type = ?", typ).
		For("UPDATE").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return terraformpackage.ErrNotFound
	}
	return err
}

// withPackages loads the platform packages of the given versions.
func (s *ProviderStore) withPackages(ctx context.Context, rows []dbProviderVersion) ([]terraformpackage.ProviderVersion, error) {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	var pkgs []dbProviderPackage
	if len(ids) > 0 {
		if err := s.db.NewSelect().Model(&pkgs).
			Where("version_id = ANY(?)", pgdialect.Array(ids)).
			Order("os", "arch").Scan(ctx); err != nil {
			return nil, err
		}
	}
	byVersion := map[string][]terraformpackage.ProviderPackage{}
	for _, p := range pkgs {
		byVersion[p.VersionID] = append(byVersion[p.VersionID], p.toDomain())
	}
	out := make([]terraformpackage.ProviderVersion, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
		out[i].Packages = byVersion[r.ID]
	}
	return out, nil
}

func (s *ProviderStore) ListProviderVersions(ctx context.Context, tenantID, registryID, namespace, typ string) (terraformpackage.Provider, []terraformpackage.ProviderVersion, error) {
	prov, err := s.getProviderRow(ctx, tenantID, registryID, namespace, typ)
	if err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	var rows []dbProviderVersion
	if err := s.db.NewSelect().Model(&rows).
		Where("provider_id = ?", prov.ID).
		Where("state = ?", terraformpackage.StateReady).
		Order("published_at", "id").Scan(ctx); err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	if len(rows) == 0 {
		return terraformpackage.Provider{}, nil, terraformpackage.ErrNotFound
	}
	versions, err := s.withPackages(ctx, rows)
	if err != nil {
		return terraformpackage.Provider{}, nil, err
	}
	return prov.toDomain(), versions, nil
}

func (s *ProviderStore) GetProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ, versionKey string) (terraformpackage.ProviderVersion, error) {
	prov, err := s.getProviderRow(ctx, tenantID, registryID, namespace, typ)
	if err != nil {
		return terraformpackage.ProviderVersion{}, err
	}
	var row dbProviderVersion
	err = s.db.NewSelect().Model(&row).
		Where("provider_id = ?", prov.ID).
		Where("version_key = ?", versionKey).
		Where("state = ?", terraformpackage.StateReady).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return terraformpackage.ProviderVersion{}, terraformpackage.ErrNotFound
	}
	if err != nil {
		return terraformpackage.ProviderVersion{}, err
	}
	versions, err := s.withPackages(ctx, []dbProviderVersion{row})
	if err != nil {
		return terraformpackage.ProviderVersion{}, err
	}
	return versions[0], nil
}

func (s *ProviderStore) PublishProviderVersion(ctx context.Context, tenantID, registryID, namespace, typ string, v terraformpackage.ProviderVersion, store func(ctx context.Context) error) (terraformpackage.Provider, terraformpackage.ProviderVersion, error) {
	var claim dbProviderVersion
	var err error
	// A failed upload deleting its empty provider row can remove the row this
	// claim just found; the provider row is then created again.
	for range 3 {
		claim, err = s.claimOnce(ctx, tenantID, registryID, namespace, typ, v)
		if !errors.Is(err, terraformpackage.ErrNotFound) {
			break
		}
	}
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	if err := store(ctx); err != nil {
		s.abandonClaim(context.WithoutCancel(ctx), claim)
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}

	var provRow dbProvider
	var verRow dbProviderVersion
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &provRow); err != nil {
			if errors.Is(err, terraformpackage.ErrNotFound) {
				return terraformpackage.ErrClaimLost
			}
			return err
		}
		res, err := tx.NewUpdate().Model(&verRow).
			Set("state = ?", terraformpackage.StateReady).
			Set("pending_since = NULL").
			Set("published_at = now()").
			Where("id = ?", claim.ID).
			Where("state = ?", terraformpackage.StatePending).
			Returning("*").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return terraformpackage.ErrClaimLost
		}
		_, err = tx.NewUpdate().Model(&provRow).
			Set("updated_at = now()").
			Where("id = ?", provRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return terraformpackage.Provider{}, terraformpackage.ProviderVersion{}, err
	}
	out := verRow.toDomain()
	out.Packages = v.Packages
	return provRow.toDomain(), out, nil
}

func (s *ProviderStore) claimOnce(ctx context.Context, tenantID, registryID, namespace, typ string, v terraformpackage.ProviderVersion) (claim dbProviderVersion, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockBlobs(ctx, tx, registryID, false); err != nil {
			return err
		}
		newProv := dbProvider{TenantID: tenantID, RegistryID: registryID, Namespace: namespace, Type: typ}
		if _, err := tx.NewInsert().Model(&newProv).On("CONFLICT (registry_id, namespace, type) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var provRow dbProvider
		if err := lockProvider(ctx, tx, tenantID, registryID, namespace, typ, &provRow); err != nil {
			return err
		}
		tombstoned, err := tombstonespg.IsTombstoned(ctx, tx, tenantID, registryID, registries.Terraform, terraformpackage.ProviderName(namespace, typ), v.VersionKey)
		if err != nil {
			return err
		}
		if tombstoned {
			return terraformpackage.ErrVersionRemoved
		}

		now := time.Now()
		claim = dbProviderVersion{
			TenantID:        tenantID,
			RegistryID:      registryID,
			ProviderID:      provRow.ID,
			Version:         v.Version,
			VersionKey:      v.VersionKey,
			Protocols:       v.Protocols,
			ShasumsDigest:   v.ShasumsDigest,
			ShasumsSize:     v.ShasumsSize,
			SignatureDigest: v.SignatureDigest,
			SigningKeyID:    v.SigningKeyID,
			PublishedBy:     v.PublishedBy,
			State:           terraformpackage.StatePending,
			PendingSince:    &now,
		}
		if claim.Protocols == nil {
			claim.Protocols = []string{}
		}
		inserted, err := tx.NewInsert().Model(&claim).On("CONFLICT DO NOTHING").Returning("*").Exec(ctx)
		if err != nil {
			return err
		}
		n, err := inserted.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			rows := make([]dbProviderPackage, len(v.Packages))
			for i, p := range v.Packages {
				rows[i] = dbProviderPackage{
					TenantID: tenantID, RegistryID: registryID, VersionID: claim.ID,
					OS: p.OS, Arch: p.Arch, Filename: p.Filename, SHA256: p.SHA256, SizeBytes: p.SizeBytes,
				}
			}
			if len(rows) > 0 {
				if _, err := tx.NewInsert().Model(&rows).Exec(ctx); err != nil {
					return err
				}
			}
			return nil
		}
		var state string
		err = tx.NewSelect().Model((*dbProviderVersion)(nil)).Column("state").
			Where("provider_id = ?", provRow.ID).
			Where("version_key = ?", v.VersionKey).
			Limit(1).Scan(ctx, &state)
		switch {
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		case state == terraformpackage.StatePending:
			return terraformpackage.ErrVersionPending
		case state == terraformpackage.StateRemoved, state == terraformpackage.StatePurged:
			return terraformpackage.ErrVersionRemoved
		}
		return terraformpackage.ErrVersionExists
	})
	return claim, err
}

// abandonClaim deletes the pending row of an upload whose blobs could not be
// written (its package rows go with it), and the provider row too when it has
// no other version.
func (s *ProviderStore) abandonClaim(ctx context.Context, claim dbProviderVersion) {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var provRow dbProvider
		err := tx.NewSelect().Model(&provRow).Where("id = ?", claim.ProviderID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return deleteProviderClaim(ctx, tx, claim)
	})
	if err != nil {
		slog.WarnContext(ctx, "terraform provider upload: abandon claim failed", "version_id", claim.ID, "err", err)
	}
}

// deleteProviderClaim deletes a pending version row (its package rows go with
// it), and its provider row when nothing else is left in it. The caller holds
// the provider lock.
func deleteProviderClaim(ctx context.Context, tx bun.Tx, claim dbProviderVersion) error {
	if _, err := tx.NewDelete().Model((*dbProviderVersion)(nil)).
		Where("id = ?", claim.ID).Where("state = ?", terraformpackage.StatePending).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewDelete().Model((*dbProvider)(nil)).
		Where("id = ?", claim.ProviderID).
		Where("NOT EXISTS (SELECT 1 FROM terraform_provider_versions WHERE provider_id = ?)", claim.ProviderID).
		Exec(ctx)
	return err
}

func (s *ProviderStore) DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error) {
	res, err := s.db.NewDelete().Model((*dbProvider)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("registry_id = ?", registryID).
		Exec(ctx)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

var _ terraformpackage.ProviderStore = (*ProviderStore)(nil)
