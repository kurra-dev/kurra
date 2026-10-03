SET statement_timeout = 0;

-- Discards every hosted Helm registry and its chart catalog. The hostname
-- claims and oci_upstreams are untouched. Chart bytes already written to
-- storage are not removed here.
DROP TABLE IF EXISTS helm_charts;
DROP TABLE IF EXISTS helm_chart_tags;
DROP TABLE IF EXISTS helm_registries;
