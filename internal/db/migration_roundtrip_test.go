package db_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/db/migrationtest"
)

func TestMigrationsRoundTrip(t *testing.T) {
	migrationtest.RoundTrip(t, db.Migrations)
}

func TestMigrationDownsRestoreSchema(t *testing.T) {
	migrationtest.DownsRestoreSchema(t, db.Migrations)
}
