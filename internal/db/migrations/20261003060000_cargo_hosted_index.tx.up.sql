SET statement_timeout = 0;

-- Every publish and every yank or unyank that changes a flag bumps the crate's
-- revision, so the sparse index file's ETag derives from one indexed row read.
ALTER TABLE cargo_packages ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;

-- When a version became ready: the index's pubtime. Unlike created_at, which
-- is the time of the pending claim, it does not change on yank or unyank.
ALTER TABLE cargo_package_versions ADD COLUMN IF NOT EXISTS published_at timestamptz NOT NULL DEFAULT now();
UPDATE cargo_package_versions SET published_at = created_at;
