SET statement_timeout = 0;

-- The source package a cached binary package was built from, when its own file
-- says so (a .deb's Source field). Advisories for a distro are filed against
-- the source package.
ALTER TABLE cached_artifacts ADD COLUMN source_name text NOT NULL DEFAULT '';
