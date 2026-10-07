SET statement_timeout = 0;

-- npm tarball rows were recorded with an empty version: npm keeps it only in
-- the tarball file name (<unscoped-name>-<version>.tgz). Fill the column in
-- from the path, as the gateway now does when it records a row, so lookups
-- and sweeps keyed by version match these rows.
WITH parsed AS (
    SELECT id,
           regexp_replace(path, '^.*/', '') AS file,
           regexp_replace(name, '^.*/', '') AS unscoped
    FROM cached_artifacts
    WHERE ecosystem = 'npm' AND version = '' AND path LIKE '%.tgz'
)
UPDATE cached_artifacts c
SET version = substr(p.file, length(p.unscoped) + 2, length(p.file) - length(p.unscoped) - 5)
FROM parsed p
WHERE c.id = p.id
  AND p.unscoped <> ''
  AND left(p.file, length(p.unscoped) + 1) = p.unscoped || '-'
  AND length(p.file) > length(p.unscoped) + 5;
