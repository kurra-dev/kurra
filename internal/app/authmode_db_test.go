package app

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/session"
)

// boundStore records the login method it is bound to.
type boundStore struct {
	session.Store
	method string
}

func (b *boundStore) RequireLoginMethod(method string) { b.method = method }

// A self-hosted server binds sessions to its login type and when it began
// running under it; with no sign-in configured to "none", so an earlier
// type's sessions are refused there too. A store that cannot record the type
// is refused.
func TestBindSessionsToAuthMode(t *testing.T) {
	since := time.Date(2026, 11, 12, 1, 2, 3, 4000, time.UTC)
	micros := "@" + strconv.FormatInt(since.UnixMicro(), 10)
	for mode, want := range map[string]string{
		"github": "github" + micros,
		"oidc":   "oidc" + micros,
		"":       noSignIn + micros,
	} {
		s := &boundStore{}
		if err := bindSessionsToAuthMode(s, mode, since); err != nil || s.method != want {
			t.Fatalf("mode %q: bound to %q, %v; want %q", mode, s.method, err, want)
		}
	}
	if sessionLoginMethod("oidc", since) == sessionLoginMethod("oidc", since.Add(time.Second)) {
		t.Fatal("two spells under one login type bind sessions alike")
	}
	if err := bindSessionsToAuthMode(struct{ session.Store }{}, "oidc", since); err == nil {
		t.Fatal("a store that cannot record a session's login type was accepted")
	}
}

func TestRecordAuthModeChange(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Mode "+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatal(err)
	}
	start := func(mode string) time.Time {
		t.Helper()
		since, err := recordAuthModeChange(ctx, database, nil, organization.ID, mode)
		if err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
		var recorded string
		if err := database.QueryRowContext(ctx, `SELECT mode FROM auth_mode_state WHERE organization_id = ?`, organization.ID).Scan(&recorded); err != nil || recorded != mode {
			t.Fatalf("after mode %q: recorded %q, %v", mode, recorded, err)
		}
		return since
	}
	first := start("oidc")
	if again := start("oidc"); !again.Equal(first) {
		t.Fatalf("a restart under the same login type moved its start from %s to %s", first, again)
	}
	start("saml")
	if back := start("oidc"); back.Equal(first) || sessionLoginMethod("oidc", back) == sessionLoginMethod("oidc", first) {
		t.Fatalf("switching back to oidc kept the first spell's start %s: its sessions would sign in again", first)
	}
	start("")
}
