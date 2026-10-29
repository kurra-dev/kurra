// Package postgres keeps the generation of each hosted registry in
// PostgreSQL: a counter that the writes changing what a registry's documents
// show move forward in their own transaction, and that a read compares its
// cached documents against.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/uptrace/bun"
)

// Bump moves the registry's generation forward. Call it in the transaction
// of the write, as its last statement: the row is the registry's own, so the
// writes of one registry queue on it until they commit, and a transaction
// that takes no other lock after it cannot deadlock on it.
func Bump(ctx context.Context, db bun.IDB, tenantID, registryID string) error {
	_, err := db.NewRaw(`INSERT INTO hosted_registry_generations (registry_id, tenant_id, generation) VALUES (?, ?, 1)
		ON CONFLICT (registry_id) DO UPDATE SET generation = hosted_registry_generations.generation + 1, updated_at = now()`,
		registryID, tenantID).Exec(ctx)
	return err
}

// Generation returns the registry's generation, as a hosteddoc.Key version:
// "0" for a registry no write has bumped.
func Generation(ctx context.Context, db bun.IDB, tenantID, registryID string) (string, error) {
	var gen int64
	err := db.NewRaw(`SELECT generation FROM hosted_registry_generations WHERE registry_id = ? AND tenant_id = ?`,
		registryID, tenantID).Scan(ctx, &gen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return strconv.FormatInt(gen, 10), nil
}
