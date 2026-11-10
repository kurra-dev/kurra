// Command auditverify independently walks and verifies one of
// audit_events' hash chains — internal/audit/postgres.Store.VerifyChain,
// run standalone against a real database rather than as part of the
// server process itself (nothing about verification depends on any
// state the server holds at write time — see VerifyChain's own doc).
// Ops-triggered (cron or manual), not an always-on service — this is
// PCI-DSS 10.5.5's "change-detection... on log data" made checkable, on
// top of (never instead of) audit_events' own DB-enforced insert-only
// trigger. See the architecture doc.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/db"
)

func main() {
	tenantID := flag.String("tenant", "", "verify this tenant's chain")
	orgID := flag.String("org", "", "verify this organization's chain; with neither flag set, verifies the system chain (events with no tenant and no organization)")
	flag.Parse()

	if *tenantID != "" && *orgID != "" {
		fmt.Fprintln(os.Stderr, "auditverify: specify at most one of --tenant or --org — a chain key is one or the other, never both")
		os.Exit(2)
	}

	ctx := context.Background()
	cfg := config.Load()
	if err := cfg.FileError(); err != nil {
		log.Fatal(err)
	}
	database, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = database.Close() }()

	store := postgres.New(database)
	result, err := store.VerifyChain(ctx, *tenantID, *orgID)
	if err != nil {
		log.Fatal(err)
	}

	label := "system chain"
	switch {
	case *tenantID != "":
		label = "tenant " + *tenantID
	case *orgID != "":
		label = "organization " + *orgID
	}

	fmt.Printf("%s: %d row(s) checked (%d pre-chaining/legacy, not itself a finding)\n",
		label, result.RowsChecked, result.RowsUnchained)
	if !result.OK() {
		fmt.Printf("TAMPER DETECTED at seq %d: %s\n", result.FirstBadSeq, result.FirstBadReason)
		os.Exit(1)
	}
	fmt.Println("OK — chain verifies clean")
}
