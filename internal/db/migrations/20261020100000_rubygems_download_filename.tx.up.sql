SET statement_timeout = 0;

-- The name a gem file is downloaded under: name-version[-platform].gem.
-- Downloads resolve a request by this name alone, so a registry never holds
-- two versions, in any state, that share one.
ALTER TABLE rubygems_package_versions ADD COLUMN filename text;

UPDATE rubygems_package_versions v
SET filename = p.name || '-' || v.version
    || CASE WHEN v.platform IN ('', 'ruby') THEN '' ELSE '-' || v.platform END || '.gem'
FROM rubygems_packages p
WHERE p.id = v.package_id;

ALTER TABLE rubygems_package_versions ALTER COLUMN filename SET NOT NULL;

DO $$
DECLARE dup text;
BEGIN
    SELECT string_agg(k, ', ') INTO dup FROM (
        SELECT registry_id::text || '/' || lower(filename) AS k
        FROM rubygems_package_versions
        GROUP BY registry_id, lower(filename)
        HAVING count(*) > 1
        LIMIT 20) d;
    IF dup IS NOT NULL THEN
        RAISE EXCEPTION 'rubygems_package_versions: versions of one registry download as the same file name (registry/file, first 20): %. Rows in any state count: delete all but one of each set with DELETE FROM rubygems_package_versions WHERE id = ..., then start again.', dup;
    END IF;
END $$;

CREATE UNIQUE INDEX uq_rubygems_package_versions_filename ON rubygems_package_versions (registry_id, lower(filename));
