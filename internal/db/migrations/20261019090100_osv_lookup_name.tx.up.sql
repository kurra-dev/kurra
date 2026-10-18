SET statement_timeout = 0;

-- The name an advisory is looked up by, in the form a request spells it for
-- the ecosystem (internal/osv.LookupName): NuGet ids lowercased and PyPI
-- names normalized per PEP 503. Go module paths in advisory data have no
-- case encoding to undo, so they are stored as they are.
ALTER TABLE osv_affected_packages ADD COLUMN lookup_name text;

UPDATE osv_affected_packages SET lookup_name = CASE kurra_ecosystem
    WHEN 'nuget' THEN lower(package_name)
    WHEN 'pypi' THEN regexp_replace(lower(package_name), '[-_.]+', '-', 'g')
    ELSE package_name
END;

ALTER TABLE osv_affected_packages ALTER COLUMN lookup_name SET NOT NULL;

DROP INDEX osv_affected_packages_lookup_idx;

CREATE INDEX osv_affected_packages_lookup_idx
    ON osv_affected_packages (kurra_ecosystem, lookup_name)
    WHERE kurra_ecosystem IS NOT NULL;
