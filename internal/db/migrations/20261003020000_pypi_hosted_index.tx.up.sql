SET statement_timeout = 0;

-- Every write to a project (upload, removal, yank, unyank, attestation)
-- bumps its revision, so the index's ETag is derived from one indexed row
-- read and changes on every write, including ones that leave the number of
-- files unchanged.
ALTER TABLE pypi_packages ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;

-- Yank (PEP 592) is a flag on the release, rendered on each of its files. The
-- file stays downloadable and listed, and the flag is reversible.
ALTER TABLE pypi_releases
    ADD COLUMN IF NOT EXISTS yanked        boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS yanked_reason text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS yanked_at     timestamptz,
    ADD COLUMN IF NOT EXISTS yanked_by     text NOT NULL DEFAULT '';

-- The flag moved to the release.
ALTER TABLE pypi_package_files
    DROP COLUMN IF EXISTS yanked,
    DROP COLUMN IF EXISTS yanked_reason;

-- The PEP 740 attestations an upload carried, stored as a content-addressed
-- object at <registry-id>/pypi/blobs/sha256/<hex>; empty when it carried none.
ALTER TABLE pypi_package_files ADD COLUMN IF NOT EXISTS provenance_sha256 text NOT NULL DEFAULT '';
