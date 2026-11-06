-- The ids of the upstream records a vulnerability is derived from (OSV 1.7's
-- "upstream"): not aliases of it, but where its CVE ids come from. Homebrew's
-- records carry their CVE and GHSA ids only here.
ALTER TABLE osv_vulnerabilities ADD COLUMN upstream text[] NOT NULL DEFAULT '{}';
