SET statement_timeout = 0;

DROP INDEX osv_affected_packages_lookup_idx;

CREATE INDEX osv_affected_packages_lookup_idx
    ON osv_affected_packages (kurra_ecosystem, package_name)
    WHERE kurra_ecosystem IS NOT NULL;

ALTER TABLE osv_affected_packages DROP COLUMN lookup_name;
