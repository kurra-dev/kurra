SET statement_timeout = 0;

-- osv_vulnerabilities: one row per OSV (https://osv.dev) record, id
-- globally unique across OSV (e.g. GHSA-xxxx-xxxx-xxxx, PYSEC-2024-1).
-- Deliberately NOT tenant-scoped — same considered exception
-- npm_advisory_cache already documents: a CVE against a public
-- package@version is the same fact for every tenant, so keying this per
-- tenant would mean paying for the same ingestion N times over. See
-- internal/osv's package doc and the OSV ingestion design.
--
-- raw holds the exact ingested bytes verbatim — every other column is a
-- convenience projection of it for querying/indexing, not the only copy.
-- This is what lets an additive OSV schema_version bump ingest cleanly
-- with no code change: encoding/json ignores fields this table's Go
-- model doesn't know about yet, but raw never loses them.
CREATE TABLE osv_vulnerabilities (
    id                text NOT NULL,
    schema_version    text NOT NULL,
    summary           text NOT NULL DEFAULT '',
    details           text NOT NULL DEFAULT '',
    aliases           text[] NOT NULL DEFAULT '{}',
    related           text[] NOT NULL DEFAULT '{}',
    published_at      timestamptz,
    modified_at       timestamptz NOT NULL,
    -- Withdrawn is a tombstone, not a delete: OSV formally retracts a
    -- record without removing it. A non-null withdrawn_at must never be
    -- used to justify a new block/quarantine decision — see
    -- osv_affected_packages_lookup_idx's WHERE clause below and
    -- internal/osv.Store.FindAffecting's doc.
    withdrawn_at      timestamptz,
    severity          jsonb NOT NULL DEFAULT '[]',
    "references"      jsonb NOT NULL DEFAULT '[]',
    credits           jsonb NOT NULL DEFAULT '[]',
    database_specific jsonb NOT NULL DEFAULT '{}',
    raw               jsonb NOT NULL,
    ingested_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id)
);

-- Delta-sync's own bookkeeping and any future "recently changed
-- advisories" view walk this in modified order.
CREATE INDEX osv_vulnerabilities_modified_idx ON osv_vulnerabilities (modified_at);

-- osv_affected_packages: one row per (vulnerability, affected package
-- entry) — an advisory naming three affected npm packages is three rows
-- here against one osv_vulnerabilities row. This is the table a proxied
-- request's advisory lookup hits.
CREATE TABLE osv_affected_packages (
    id                  bigserial NOT NULL,
    vulnerability_id    text NOT NULL REFERENCES osv_vulnerabilities(id) ON DELETE CASCADE,
    -- osv_ecosystem is OSV's own raw string (e.g. "npm", "Alpine:v3.17"),
    -- kept verbatim. kurra_ecosystem is the internal/registry.Adapter
    -- name it normalizes to (internal/osv.NormalizeEcosystem) — null when
    -- this OSV ecosystem has no kurra adapter yet, which is expected and
    -- harmless (see osv_affected_packages_lookup_idx below), not an
    -- ingestion error.
    osv_ecosystem       text NOT NULL,
    kurra_ecosystem     text,
    package_name        text NOT NULL,
    purl                text NOT NULL DEFAULT '',
    ranges              jsonb NOT NULL DEFAULT '[]',
    versions            text[] NOT NULL DEFAULT '{}',
    ecosystem_specific  jsonb NOT NULL DEFAULT '{}',
    database_specific   jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (id)
);

-- The hot-path lookup: "every vulnerability affecting kurra_ecosystem/
-- package_name" — what a proxied pull-through request's advisory check
-- calls (internal/osv.Store.FindAffecting). Only rows with a resolved
-- kurra_ecosystem are ever queried this way, so the index only needs to
-- cover those — an ecosystem kurra has no adapter for costs storage, not
-- lookup performance.
CREATE INDEX osv_affected_packages_lookup_idx
    ON osv_affected_packages (kurra_ecosystem, package_name)
    WHERE kurra_ecosystem IS NOT NULL;

CREATE INDEX osv_affected_packages_vuln_idx ON osv_affected_packages (vulnerability_id);

-- Fast-path exact-version containment for advisories that enumerate
-- versions explicitly (common in OSV data), letting a lookup skip
-- ecosystem-specific range evaluation (semver/PEP 440/...) entirely when
-- it hits.
CREATE INDEX osv_affected_packages_versions_gin_idx
    ON osv_affected_packages USING gin (versions);

-- osv_ecosystem_sync_state: one row per OSV ecosystem this deployment
-- proactively syncs (enterprise/osvingest). Absence of a row means "never
-- enabled," not "enabled but never synced" — internal/osv.Store.
-- GetSyncState's ok=false case.
CREATE TABLE osv_ecosystem_sync_state (
    osv_ecosystem         text NOT NULL,
    kurra_ecosystem       text NOT NULL,
    enabled               boolean NOT NULL DEFAULT true,
    last_full_sync_at     timestamptz,
    last_delta_sync_at    timestamptz,
    last_modified_cursor  timestamptz NOT NULL DEFAULT '-infinity',
    updated_at            timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (osv_ecosystem)
);
