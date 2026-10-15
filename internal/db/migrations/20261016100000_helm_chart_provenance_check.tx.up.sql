SET statement_timeout = 0;

-- What checking a chart's provenance file found when the chart was published to
-- a hosted Helm registry: sig_state is empty until a check ran (a chart
-- published before this was never checked), sig_key_id the fingerprint of the
-- registered key that vouched for it, and sig_reason why nothing did.
ALTER TABLE helm_chart_versions
    ADD COLUMN sig_state       text        NOT NULL DEFAULT '',
    ADD COLUMN sig_key_id      text        NOT NULL DEFAULT '',
    ADD COLUMN sig_reason      text        NOT NULL DEFAULT '',
    ADD COLUMN sig_verified_at timestamptz NULL;
