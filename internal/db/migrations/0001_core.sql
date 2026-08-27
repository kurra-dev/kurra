-- Core multi-tenant schema: tenants, projects, users, memberships, API
-- tokens, and usage counters. See internal/tenancy, internal/auth, and
-- internal/usage for the Go types and stores built on top of these tables.

CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE tenants (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL,
    slug       text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE projects (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    slug       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);

CREATE TABLE users (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    email      text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email)
);

-- Shared by memberships.role and api_tokens.role: a token carries the same
-- role vocabulary a user membership would, since bootstrap-era tokens stand
-- in for a logged-in admin until SSO/login ships (see the product scope doc).
CREATE TYPE membership_role AS ENUM ('admin', 'member', 'read_only');

-- A separate table (rather than a role column on users) so a user can
-- belong to more than one tenant later without a schema change.
CREATE TABLE memberships (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    role       membership_role NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, tenant_id)
);

-- Bearer tokens for both the ecosystem fetch path and the admin API.
-- project_id NULL means the token is tenant-wide rather than scoped to one
-- project. Only token_hash is ever stored — the plaintext is returned once
-- at creation and never persisted.
CREATE TABLE api_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    project_id   uuid REFERENCES projects(id) ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE,
    role         membership_role NOT NULL,
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at   timestamptz
);

CREATE INDEX idx_api_tokens_tenant ON api_tokens(tenant_id);

-- Usage metering plumbing (the product scope doc Phase 1): one row per
-- tenant/project/ecosystem/day, upserted per request rather than one row
-- per request. project_id is nullable (tenant-wide usage), so the unique
-- key uses an expression index rather than a PRIMARY KEY, which can't
-- contain COALESCE.
CREATE TABLE usage_daily_counters (
    id               bigserial PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    project_id       uuid REFERENCES projects(id) ON DELETE CASCADE,
    ecosystem        text NOT NULL,
    day              date NOT NULL,
    request_count    bigint NOT NULL DEFAULT 0,
    cache_hit_count  bigint NOT NULL DEFAULT 0,
    bytes_served     bigint NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX idx_usage_daily_counters_key
    ON usage_daily_counters (
        tenant_id,
        COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid),
        ecosystem,
        day
    );
