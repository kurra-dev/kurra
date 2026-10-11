// Package postgres is the PostgreSQL implementation of
// telemetry.StateStore.
package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/telemetry"
)

// singletonID is the telemetry_state table's one and only row — same
// "tenant-neutral, one row per deployment" shape
// enterprise/license/postgres's license_state uses, but living in OSS
// since every build needs its own instance_id.
const singletonID = "singleton"

type dbState struct {
	bun.BaseModel `bun:"table:telemetry_state,alias:ts"`

	ID         string    `bun:"id,pk"`
	InstanceID string    `bun:"instance_id,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`

	LastCheckInAt time.Time `bun:"last_check_in_at,nullzero"`
}

// Store implements telemetry.StateStore against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// GetOrCreate is the HA-safe "whoever gets there first wins" path: an
// INSERT ... ON CONFLICT DO NOTHING with a freshly generated
// InstanceID, immediately followed by a read — so a concurrent replica
// racing this same call either wins the insert (reads back its own
// value) or loses it (reads back whichever replica won), never two
// different InstanceIDs for the same deployment.
func (s *Store) GetOrCreate(ctx context.Context) (telemetry.State, error) {
	candidate := &dbState{ID: singletonID, InstanceID: newInstanceID()}
	if _, err := s.db.NewInsert().
		Model(candidate).
		On("CONFLICT (id) DO NOTHING").
		Exec(ctx); err != nil {
		return telemetry.State{}, err
	}

	row := new(dbState)
	if err := s.db.NewSelect().Model(row).Where("id = ?", singletonID).Scan(ctx); err != nil {
		return telemetry.State{}, err
	}
	return telemetry.State{InstanceID: row.InstanceID, LastCheckInAt: row.LastCheckInAt}, nil
}

// RecordCheckIn stores at as the deployment's last successful check-in.
func (s *Store) RecordCheckIn(ctx context.Context, at time.Time) error {
	_, err := s.db.NewUpdate().
		Model((*dbState)(nil)).
		Set("last_check_in_at = ?", at).
		Where("id = ?", singletonID).
		Exec(ctx)
	return err
}

func newInstanceID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failing is a broken host, not a recoverable
		// condition — same posture enterprise/license's own
		// newInstanceID already takes.
		panic("telemetry: read random bytes: " + err.Error())
	}
	return "inst_" + hex.EncodeToString(b)
}

var _ telemetry.StateStore = (*Store)(nil)
