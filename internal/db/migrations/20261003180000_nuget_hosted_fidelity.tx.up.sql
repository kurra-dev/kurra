SET statement_timeout = 0;

-- Each write to a package (a version becoming ready, a version listed or
-- unlisted, a deprecation set or cleared) bumps its revision, so the package's
-- ETag derives from one indexed row read. updated_at moves forward by at least
-- a second on every bump, so a client that revalidates with If-Modified-Since
-- alone sees the change.
ALTER TABLE nuget_packages ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;

-- When a version became ready: the time registration reports. created_at is
-- the time of the pending claim.
ALTER TABLE nuget_package_versions ADD COLUMN IF NOT EXISTS published_at timestamptz NOT NULL DEFAULT now();
UPDATE nuget_package_versions SET published_at = created_at;

-- A version's deprecation as registration reports it: reasons, a message and
-- an optional alternate package. NULL when the version is not deprecated.
ALTER TABLE nuget_package_versions ADD COLUMN IF NOT EXISTS deprecation jsonb;
