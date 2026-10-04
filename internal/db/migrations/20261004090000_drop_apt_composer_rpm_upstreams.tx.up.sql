SET statement_timeout = 0;

-- Apt, Composer and RPM mirrors are registries of the registry model, so the
-- tables that held a tenant's configured upstreams of those ecosystems, and
-- the per-ecosystem credentials filed under them, are gone.
DELETE FROM upstream_credentials WHERE ecosystem IN ('apt', 'composer', 'rpm');
DROP TABLE IF EXISTS apt_upstreams;
DROP TABLE IF EXISTS composer_upstreams;
DROP TABLE IF EXISTS rpm_upstreams;
