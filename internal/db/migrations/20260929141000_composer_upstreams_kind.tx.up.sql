SET statement_timeout = 0;

-- Splits a tenant's configured Composer upstream into two flavors: a
-- "mirror" (kurra proxies a real Packagist/Satis repo, the only kind
-- that existed before this migration — the default, backfilled onto
-- every existing row) or a "published" one (kurra is the origin,
-- serving packages a tenant uploaded via the admin API instead of
-- proxying anything — see enterprise/composerpublish and
-- the Composer ecosystem design's Group C). One upstream row, one
-- admin resource, dispatched by this column — not a second parallel
-- concept the way a fixed-upstream ecosystem's shadow-check publish
-- extensions need.
ALTER TABLE composer_upstreams
    ADD COLUMN kind text NOT NULL DEFAULT 'mirror'
    CONSTRAINT composer_upstreams_kind_check CHECK (kind IN ('mirror', 'published'));
