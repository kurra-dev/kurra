package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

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
		slog.Warn("no sign-in is configured (auth.mode): nobody can sign in to the web console until it is set; the API and package clients take tokens")
	} else if !secureConsoleOrigin(cfg.BaseURL) {
		slog.Warn("console sign-in needs an https:// base URL (or localhost): browsers drop the session cookie over plain http, so sign-in loops back to the sign-in page", "base_url", cfg.BaseURL)
	}
	return nil
}

// secureConsoleOrigin reports whether a browser keeps the always-Secure
// session cookie for baseURL: https, or a loopback host.
func secureConsoleOrigin(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Scheme, "https") {
		return true
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// noSignIn is the login method sessions are bound to on a self-hosted
// server with no sign-in configured, so the sessions of an earlier login type
// are refused there too.
const noSignIn = "none"

// sessionLoginMethod is what a self-hosted server's sessions are bound to:
// the login type and when the server began running under it, so a switch
// away and back again does not revive the sessions of the first spell.
func sessionLoginMethod(mode string, since time.Time) string {
	if mode == "" {
		mode = noSignIn
	}
	return mode + "@" + strconv.FormatInt(since.UTC().UnixMicro(), 10)
}

// bindSessionsToAuthMode makes sessions refuse any session not signed in
// under the self-hosted server's auth.mode since since, when the server began
// running under it (see session.LoginMethodBound): switching the login type
// ends every older browser session at its next request, on every replica,
// however the switch was rolled out.
func bindSessionsToAuthMode(sessions session.Store, mode string, since time.Time) error {
	bound, ok := sessions.(session.LoginMethodBound)
	if !ok {
		return errors.New("the session store cannot record a session's login type")
	}
	bound.RequireLoginMethod(sessionLoginMethod(mode, since))
	return nil
}

// recordAuthModeChange records the login type a self-hosted organization
// starts under and audits a change from the last one, and returns when the
// organization began running under the current type. The sessions of the old
// type need no sweep: bindSessionsToAuthMode refuses them. Replicas starting
// together take the organization's lock in turn, and only the first to see the
// change records it, so all of them read the same start. The first start that
// records a mode audits nothing.
func recordAuthModeChange(ctx context.Context, database *bun.DB, auditLogger *audit.Logger, organizationID, mode string) (time.Time, error) {
	var previous string
	var since time.Time
	changed := false
	err := database.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`, "auth_mode:"+organizationID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT mode, changed_at FROM auth_mode_state WHERE organization_id = ?`, organizationID).Scan(&previous, &since)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return tx.QueryRowContext(ctx, `INSERT INTO auth_mode_state (organization_id, mode) VALUES (?, ?) RETURNING changed_at`, organizationID, mode).Scan(&since)
		case err != nil:
			return err
		case previous == mode:
			return nil
		}
		changed = true
		return tx.QueryRowContext(ctx, `UPDATE auth_mode_state SET mode = ?, changed_at = now() WHERE organization_id = ? RETURNING changed_at`, mode, organizationID).Scan(&since)
	})
	if err != nil {
		return time.Time{}, err
	}
	if !changed {
		return since, nil
	}
	slog.Warn("auth.mode changed: browser sessions of the old login type no longer sign in", "from", previous, "to", mode)
	if auditLogger != nil {
		if err := auditLogger.Record(ctx, audit.Event{
			Actor: "system", Action: audit.ActionAuthModeChange, OrganizationID: organizationID,
			Metadata: map[string]any{"from": previous, "to": mode},
		}); err != nil {
			slog.Warn("audit record failed", "action", audit.ActionAuthModeChange, "err", err)
		}
	}
	return since, nil
}
