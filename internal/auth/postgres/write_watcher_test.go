package postgres

import "testing"

func TestWritesIdentityTables(t *testing.T) {
	cases := []struct {
		query string
		want  bool
	}{
		// What the stores send.
		{`UPDATE "api_tokens" AS "tok" SET revoked_at = now() WHERE (id = '1')`, true},
		{`UPDATE api_tokens t SET revoked_at = now() WHERE t.tenant_id = '1'`, true},
		{`DELETE FROM "api_token_permissions" WHERE (token_id = '1')`, true},
		{`UPDATE "api_token_registries" SET registry_id = '2'`, true},
		{`INSERT INTO "memberships" ("user_id", "tenant_id", "role_id") VALUES ('1', '2', '3')`, true},
		{`DELETE FROM "memberships" AS "m" WHERE (user_id = '1' AND tenant_id = '2')`, true},
		{`UPDATE "memberships" AS "m" SET "role_id" = '3' WHERE (user_id = '1')`, true},
		{`UPDATE "tenants" AS "t" SET deleted_at = now() WHERE (id = '1' AND deleted_at IS NULL)`, true},
		{`UPDATE "roles" AS "r" SET "name" = 'ci' WHERE (id = '1')`, true},
		{`DELETE FROM "role_permissions" AS "rp" WHERE (role_id = '1')`, true},
		{`UPDATE "service_principals" AS "sp" SET disabled_at = now() WHERE (id = '1')`, true},
		{`DELETE FROM "users" AS "u" WHERE (id = '1')`, true},
		{`DELETE FROM organizations WHERE id = '1'`, true},
		{`DELETE FROM registries WHERE id = '1'`, true},
		{`TRUNCATE TABLE audit_events, api_tokens CASCADE`, true},
		{`MERGE INTO memberships m USING x ON true WHEN MATCHED THEN DELETE`, true},
		// Spellings.
		{`update ONLY public.api_tokens set name = 'x'`, true},
		{"\n  delete from \"public\".\"tenants\" where id = '1'", true},
		{`WITH gone AS (DELETE FROM memberships WHERE user_id = '1' RETURNING tenant_id) SELECT count(*) FROM gone`, true},
		{`INSERT INTO catalog (a) VALUES ('x'); UPDATE tenants SET name = 'y'`, true},
		{`/* note */ UPDATE api_tokens SET name = 'x'`, true},
		// Minting a token changes no other token's verification; an upsert
		// or merge into a token table can.
		{`INSERT INTO api_tokens (token_hash) VALUES ('x') ON CONFLICT (token_hash) DO UPDATE SET revoked_at = NULL`, true},
		{`MERGE INTO api_tokens t USING x ON true WHEN MATCHED THEN UPDATE SET name = 'y'`, true},
		{`WITH t AS (INSERT INTO api_tokens (name) VALUES ('x') RETURNING id) UPDATE memberships SET role_id = '1'`, true},

		// Reads, and writes elsewhere.
		{`SELECT "tok"."id" FROM "api_tokens" AS "tok" WHERE (token_hash = '\x00')`, false},
		{`SELECT role_id FROM memberships WHERE user_id = '1' FOR UPDATE`, false},
		{`UPDATE "users" AS "u" SET last_login_at = now() WHERE (id = '1')`, false},
		{`UPDATE "registries" AS "r" SET display_name = 'x' WHERE (id = '1')`, false},
		{`INSERT INTO organizations (name) VALUES ('Acme')`, false},
		{`INSERT INTO catalog (tenant_id, name) SELECT id, 'x' FROM tenants ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name`, false},
		{`INSERT INTO audit_events (detail) VALUES ('UPDATE api_tokens SET revoked_at = NULL')`, false},
		{`INSERT INTO audit_events (detail) VALUES ('it''s; DELETE FROM memberships')`, false},
		{`INSERT INTO audit_events (detail) VALUES ($$DELETE FROM memberships$$)`, false},
		{`-- DELETE FROM memberships
INSERT INTO audit_events (detail) VALUES ('x')`, false},
		{`UPDATE org_memberships SET role = 'owner'`, false},
		{`UPDATE "api_tokens_archive" SET x = 1`, false},
		{`INSERT INTO "api_tokens" ("id", "tenant_id") VALUES (DEFAULT, '1') RETURNING *`, false},
		{`INSERT INTO "api_token_permissions" ("token_id", "permission_key") VALUES ('1', 'k')`, false},
		{`INSERT INTO "api_token_registries" ("token_id", "tenant_id", "registry_id") VALUES ('1', '2', '3')`, false},
		{`INSERT INTO api_tokens (name) VALUES ('x') ON CONFLICT DO NOTHING`, false},
		{`BEGIN`, false},
		{``, false},
	}
	for _, c := range cases {
		if got := writesIdentityTables(c.query); got != c.want {
			t.Errorf("writesIdentityTables(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}

// Only plain UPDATEs and DELETEs of api_tokens rows, with no other identity
// write beside them, are token-row writes.
func TestIdentityWriteTokenRows(t *testing.T) {
	cases := []struct {
		query string
		want  writeKind
	}{
		{`UPDATE "api_tokens" AS "tok" SET revoked_at = now() WHERE (id = '1') RETURNING "token_hash"`, writeTokenRows},
		{`update only public.api_tokens set expires_at = now()`, writeTokenRows},
		{`DELETE FROM "api_tokens" AS "tok" WHERE (id = '1')`, writeTokenRows},
		{`UPDATE api_tokens SET name = 'x'; UPDATE api_tokens SET name = 'y'`, writeTokenRows},
		{`WITH x AS (UPDATE api_tokens SET revoked_at = now() RETURNING created_by) DELETE FROM memberships WHERE user_id IN (SELECT created_by FROM x)`, writeOther},
		{`UPDATE api_tokens SET name = 'x'; UPDATE tenants SET name = 'y'`, writeOther},
		{`UPDATE "api_token_permissions" SET permission_key = 'k'`, writeOther},
		{`DELETE FROM "api_token_registries" WHERE (token_id = '1')`, writeOther},
		{`MERGE INTO api_tokens t USING x ON true WHEN MATCHED THEN UPDATE SET name = 'y'`, writeOther},
		{`INSERT INTO api_tokens (token_hash) VALUES ('x') ON CONFLICT (token_hash) DO UPDATE SET revoked_at = NULL`, writeOther},
		{`TRUNCATE api_tokens`, writeOther},
		{`INSERT INTO "api_tokens" ("id") VALUES (DEFAULT)`, writeNone},
		{`SELECT 1 FROM api_tokens`, writeNone},
	}
	for _, c := range cases {
		if got := identityWrite(c.query); got != c.want {
			t.Errorf("identityWrite(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}

func BenchmarkWritesIdentityTables(b *testing.B) {
	queries := []string{
		`SELECT "tok"."id", "tok"."tenant_id" FROM "api_tokens" AS "tok" WHERE (token_hash = '\x00') AND (revoked_at IS NULL)`,
		`INSERT INTO "catalog_entries" ("tenant_id", "ecosystem", "name", "version") VALUES ('a', 'npm', 'left-pad', '1.3.0') ON CONFLICT DO UPDATE SET "accessed_at" = now()`,
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		writesIdentityTables(queries[i%len(queries)])
	}
}
