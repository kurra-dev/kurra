DROP TRIGGER osv_live_counts_truncate ON osv_vulnerabilities;
DROP TRIGGER osv_live_counts_delete ON osv_vulnerabilities;
DROP TRIGGER osv_live_counts_update ON osv_vulnerabilities;
DROP TRIGGER osv_live_counts_insert ON osv_vulnerabilities;
DROP FUNCTION osv_live_counts_on_truncate();
DROP FUNCTION osv_live_counts_on_write();
DROP FUNCTION osv_live_counts_add(bigint);
DROP TABLE osv_live_counts;
