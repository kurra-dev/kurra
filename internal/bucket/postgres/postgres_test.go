package postgres

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/db"
)

// connect opens a migrated database and returns a store plus a tenant of its
// own, removed (with its bucket) when the test ends.
func connect(t *testing.T) (*Store, string) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var org, tenant string
	if err := database.NewRaw(`INSERT INTO organizations (name) VALUES ('bucket-test') RETURNING id`).Scan(ctx, &org); err != nil {
		t.Fatalf("organization: %v", err)
	}
	if err := database.NewRaw(`INSERT INTO tenants (name, slug, organization_id) VALUES ('bucket-test', ?, ?) RETURNING id`,
		fmt.Sprintf("bucket-test-%d", time.Now().UnixNano()), org).Scan(ctx, &tenant); err != nil {
		t.Fatalf("tenant: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM tenants WHERE id = ?`, tenant)
		_, _ = database.ExecContext(context.Background(), `DELETE FROM organizations WHERE id = ?`, org)
	})
	return New(database), tenant
}

func TestSetBucket_ExternalIDOutlivesModeSwitches(t *testing.T) {
	store, tenant := connect(t)
	ctx := t.Context()
	static := bucket.SetBucketParams{Bucket: "acme", Region: "us-east-1", AuthMode: bucket.AuthModeStatic, AccessKeyID: "AKIA", SecretAccessKey: "s"}
	role := bucket.SetBucketParams{Bucket: "acme", Region: "us-east-1", AuthMode: bucket.AuthModeAssumeRole, RoleARN: "arn:aws:iam::123456789012:role/kurra-bucket"}

	first, err := store.SetBucket(ctx, tenant, static)
	if err != nil {
		t.Fatal(err)
	}
	if first.ExternalID == "" {
		t.Fatal("a static bucket got no external id")
	}
	for i, params := range []bucket.SetBucketParams{role, static, role} {
		got, err := store.SetBucket(ctx, tenant, params)
		if err != nil {
			t.Fatalf("set %d: %v", i, err)
		}
		if got.AuthMode != params.AuthMode || got.ExternalID != first.ExternalID {
			t.Fatalf("set %d (%s): external id %q, want %q kept", i, params.AuthMode, got.ExternalID, first.ExternalID)
		}
	}
	stored, err := store.GetBucket(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if stored.AuthMode != bucket.AuthModeAssumeRole || stored.RoleARN != role.RoleARN || stored.AccessKeyID != "" || stored.ExternalID != first.ExternalID {
		t.Fatalf("stored = %+v", stored)
	}
}
