SET statement_timeout = 0;

-- Yank on RubyGems removes a version, as it does on rubygems.org: the state
-- column carries it (removed, purged) and a tombstone keeps the version from
-- being pushed again, so the reversible flag has no use.
ALTER TABLE rubygems_package_versions DROP COLUMN IF EXISTS yanked;
