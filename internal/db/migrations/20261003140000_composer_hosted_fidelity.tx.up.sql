SET statement_timeout = 0;

-- Each write to a package (a version becoming ready, a dev upload replacing
-- another, the abandoned flag changing) bumps its revision, so the package's
-- ETag derives from one indexed row read. updated_at moves forward by at
-- least a second on every bump, so a client that revalidates with
-- If-Modified-Since alone sees the change.
ALTER TABLE composer_packages ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;

-- Composer's abandoned flag: every version entry of the package carries it,
-- with the replacement package when one is named.
ALTER TABLE composer_packages ADD COLUMN IF NOT EXISTS abandoned boolean NOT NULL DEFAULT false;
ALTER TABLE composer_packages ADD COLUMN IF NOT EXISTS replacement text NOT NULL DEFAULT '';

-- When a version became ready: the time its entry reports. created_at is the
-- time of the pending claim.
ALTER TABLE composer_package_versions ADD COLUMN IF NOT EXISTS published_at timestamptz NOT NULL DEFAULT now();
UPDATE composer_package_versions SET published_at = created_at;

-- A dev version (a branch) moves: uploading it again makes the earlier upload
-- superseded. A superseded upload keeps its row, and stays downloadable by its
-- reference for the registry's retention window counted from removed_at.
ALTER TABLE composer_package_versions DROP CONSTRAINT IF EXISTS composer_package_versions_state_check;
ALTER TABLE composer_package_versions ADD CONSTRAINT composer_package_versions_state_check
    CHECK (state IN ('pending', 'ready', 'superseded', 'removed', 'purged'));

-- A release is held once in any state, under every spelling of it. A dev
-- version has one pending upload and one ready upload at a time; the history
-- behind them is unbounded.
ALTER TABLE composer_package_versions DROP CONSTRAINT IF EXISTS composer_package_versions_package_id_version_key;
ALTER TABLE composer_package_versions DROP CONSTRAINT IF EXISTS composer_package_versions_package_id_version_key_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_composer_package_versions_release
    ON composer_package_versions(package_id, version_key) WHERE NOT dev;
CREATE UNIQUE INDEX IF NOT EXISTS idx_composer_package_versions_dev_pending
    ON composer_package_versions(package_id, version_key) WHERE dev AND state = 'pending';
CREATE UNIQUE INDEX IF NOT EXISTS idx_composer_package_versions_dev_ready
    ON composer_package_versions(package_id, version_key) WHERE dev AND state = 'ready';
-- Downloads look a version up by its spelling.
CREATE INDEX IF NOT EXISTS idx_composer_package_versions_spelling
    ON composer_package_versions(package_id, version);
