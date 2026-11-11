package app

import (
	"context"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/session"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type revokeRecorder struct {
	session.Store
	revoked []string
}

func (r *revokeRecorder) RevokeAllForUser(_ context.Context, userID string) error {
	r.revoked = append(r.revoked, userID)
	return nil
}

func TestEndSessionsOnAuthModeChange(t *testing.T) {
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
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Mode "+suffix)
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(database, rbacpg.New(database))
	var users []string
	for _, name := range []string{"a", "b"} {
		u, err := tenants.CreateUser(ctx, organization.ID, name+"-"+suffix+"@example.com")
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, u.ID)
	}
	sort.Strings(users)

	step := func(mode string, wantUsers int) {
		t.Helper()
		rec := &revokeRecorder{}
		n, err := endSessionsOnAuthModeChange(ctx, database, rec, nil, organization.ID, mode)
		if err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
		if n != wantUsers || len(rec.revoked) != wantUsers {
			t.Fatalf("mode %q: ended %d (%v), want %d", mode, n, rec.revoked, wantUsers)
		}
		if wantUsers > 0 {
			sort.Strings(rec.revoked)
			if rec.revoked[0] != users[0] || rec.revoked[1] != users[1] {
				t.Fatalf("mode %q: revoked %v, want %v", mode, rec.revoked, users)
			}
		}
	}
	step("github", 0) // the first start records the mode
	step("github", 0) // same mode
	step("oidc", 2)   // switch ends everyone's sessions
	step("oidc", 0)
	step("", 2) // leaving sign-in altogether counts too
}
