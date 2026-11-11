package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/session"
)

// checkAuthMode enforces one login type outside SaaS: GitHub sign-in may be
// configured only when auth.mode is github. SaaS ignores auth.mode.
func checkAuthMode(cfg config.Config, singleOrganization bool) error {
	if !singleOrganization {
		if cfg.AuthModeSet {
			slog.Warn("auth.mode (KURRA_AUTH_MODE) is ignored in SaaS, where every organization chooses its own sign-in")
		}
		return nil
	}
	if cfg.GitHubClientID != "" && cfg.AuthMode != config.AuthModeGitHub {
		return fmt.Errorf("auth.github is configured but auth.mode is %s: a self-hosted instance runs one login type; remove the GitHub settings or set auth.mode to github", cfg.AuthMode)
	}
	if cfg.AuthMode == "" {
		slog.Info("no sign-in is configured (auth.mode): the console is reachable with API tokens only")
	}
	return nil
}

// endSessionsOnAuthModeChange ends every browser session of a self-hosted
// organization when it starts under a login type other than its last, so a
// session from the old login type does not outlive the switch. Replicas
// starting together take the organization's lock in turn, and only the first
// to see the change ends the sessions. The first start that records a mode
// ends nothing. It returns how many users' sessions were ended.
func endSessionsOnAuthModeChange(ctx context.Context, database *bun.DB, sessions session.Store, auditLogger *audit.Logger, organizationID, mode string) (int, error) {
	var previous string
	changed := false
	err := database.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`, "auth_mode:"+organizationID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT mode FROM auth_mode_state WHERE organization_id = ?`, organizationID).Scan(&previous)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `INSERT INTO auth_mode_state (organization_id, mode) VALUES (?, ?)`, organizationID, mode)
			return err
		case err != nil:
			return err
		case previous == mode:
			return nil
		}
		changed = true
		_, err = tx.ExecContext(ctx, `UPDATE auth_mode_state SET mode = ?, changed_at = now() WHERE organization_id = ?`, mode, organizationID)
		return err
	})
	if err != nil || !changed {
		return 0, err
	}
	rows, err := database.QueryContext(ctx, `SELECT id FROM users WHERE organization_id = ?`, organizationID)
	if err != nil {
		return 0, err
	}
	var users []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		users = append(users, id)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range users {
		if err := sessions.RevokeAllForUser(ctx, id); err != nil {
			return 0, fmt.Errorf("ending sessions after the auth.mode change: %w", err)
		}
	}
	slog.Warn("auth.mode changed: every browser session ended", "from", previous, "to", mode, "users", len(users))
	if auditLogger != nil {
		if err := auditLogger.Record(ctx, audit.Event{
			Actor: "system", Action: audit.ActionAuthModeChange, OrganizationID: organizationID,
			Metadata: map[string]any{"from": previous, "to": mode, "users": len(users)},
		}); err != nil {
			slog.Warn("audit record failed", "action", audit.ActionAuthModeChange, "err", err)
		}
	}
	return len(users), nil
}
