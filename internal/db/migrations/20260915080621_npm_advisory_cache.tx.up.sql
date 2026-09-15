SET statement_timeout = 0;

-- Shared cache of npm security-advisory data for one exact
-- (ecosystem, package, version) triple, backing the
-- advisories/bulk and audits/quick proxy endpoints
-- (internal/advisory, internal/api/npm.go). Deliberately NOT
-- tenant-scoped, a considered exception to this repo's usual
-- tenant-from-the-start rule: an advisory against a public
-- package@version is the same fact for every tenant that has it
-- cached, so keying this per-tenant would just mean paying the
-- same upstream lookup N times instead of once. See
-- the advisory cache design's "Key design
-- insight" section.
--
-- ecosystem is carried (rather than hardcoding "npm" into the
-- table name) purely for symmetry if this ever generalizes to
-- another ecosystem's own advisory API later — nothing here
-- assumes it's ever anything but 'npm' today.
CREATE TABLE npm_advisory_cache (
    ecosystem    text NOT NULL DEFAULT 'npm',
    package_name text NOT NULL,
    version      text NOT NULL,
    advisories   jsonb NOT NULL,
    checked_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ecosystem, package_name, version)
);

-- The periodic sweep (internal/advisory's River periodic job) walks
-- this table in checked_at order to find the most-stale rows first;
-- without an index that's a full-table sort on every sweep tick.
CREATE INDEX npm_advisory_cache_checked_at_idx ON npm_advisory_cache (checked_at);
