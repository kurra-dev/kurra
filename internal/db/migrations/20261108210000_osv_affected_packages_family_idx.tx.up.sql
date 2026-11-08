SET statement_timeout = 0;

-- Reads an OSV family no kurra ecosystem maps to (Wolfi, Bitnami) by family
-- and name; osv_affected_packages_lookup_idx covers only mapped rows.
CREATE INDEX osv_affected_packages_family_idx
    ON osv_affected_packages (split_part(osv_ecosystem, ':', 1), lookup_name)
    WHERE kurra_ecosystem IS NULL;
