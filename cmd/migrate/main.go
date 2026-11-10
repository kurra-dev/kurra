// Command migrate is kurra's migration CLI: generate new migration
// files, and inspect/apply/roll back migrations against a database. See
// the architecture doc.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"

	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/db"
)

const migrationsDir = "internal/db/migrations"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	ctx := context.Background()
	cmd, args := os.Args[1], os.Args[2:]

	var err error
	switch cmd {
	case "create":
		err = runCreate(args)
	case "up":
		err = runUp(ctx)
	case "down":
		err = runDown(ctx)
	case "status":
		err = runStatus(ctx)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: go run ./cmd/migrate <command> [args]

commands:
  create <name>   generate a new migration pair under internal/db/migrations
  up              apply pending migrations
  down            roll back the last migration group
  status          show applied/pending migrations`)
}

// runCreate writes a new <timestamp>_<name>.tx.{up,down}.sql pair. No
// database connection needed — it only touches the filesystem.
func runCreate(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: migrate create <name>")
	}

	migrations := migrate.NewMigrations(migrate.WithMigrationsDirectory(migrationsDir))
	migrator := migrate.NewMigrator(nil, migrations)

	files, err := migrator.CreateTxSQLMigrations(context.Background(), args[0])
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Println("created", f.Path)
	}
	return nil
}

func runUp(ctx context.Context) error {
	database, err := connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()

	return db.Migrate(ctx, database)
}

func runDown(ctx context.Context) error {
	database, err := connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()

	return db.Rollback(ctx, database)
}

func runStatus(ctx context.Context) error {
	database, err := connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()

	migrations, err := db.Status(ctx, database)
	if err != nil {
		return err
	}

	for _, m := range migrations {
		state := "pending"
		if m.IsApplied() {
			state = "applied " + m.MigratedAt.Format("2006-01-02 15:04:05")
		}
		fmt.Printf("%-40s %s\n", m.Name, state)
	}
	return nil
}

func connect(ctx context.Context) (*bun.DB, error) {
	cfg := config.Load()
	if err := cfg.FileError(); err != nil {
		return nil, err
	}
	return db.Connect(ctx, cfg.DatabaseURL)
}
