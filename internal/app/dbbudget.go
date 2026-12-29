package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/uptrace/bun"
)

// connectionSlotsQuery is how many connections the server takes from roles
// that aren't superusers: max_connections less the slots it reserves.
const connectionSlotsQuery = `SELECT current_setting('max_connections')::int
	- current_setting('superuser_reserved_connections')::int
	- coalesce(nullif(current_setting('reserved_connections', true), '')::int, 0)`

// warnIfPoolsExceedServer warns when this process's pools together may open
// more connections than the database accepts. A failed lookup is only
// logged: it must not stop the server.
func warnIfPoolsExceedServer(ctx context.Context, database bun.IDB, pools map[string]int) {
	var slots int
	if err := database.QueryRowContext(ctx, connectionSlotsQuery).Scan(&slots); err != nil {
		slog.Debug("could not read the database's connection limit", "err", err)
		return
	}
	if msg := poolBudgetWarning(pools, slots); msg != "" {
		slog.Warn(msg, "pools", pools, "server_slots", slots)
	}
}

// poolBudgetWarning is the warning for pools against slots, or "" when they fit.
func poolBudgetWarning(pools map[string]int, slots int) string {
	total := 0
	for _, n := range pools {
		total += n
	}
	if total <= slots {
		return ""
	}
	return fmt.Sprintf("kurra's database pools can open %d connections per replica, but the database accepts %d (max_connections less its reserved slots): under load, requests fail with too many connections. Lower database.max_open_conns, or use a larger database", total, slots)
}
