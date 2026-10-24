SET statement_timeout = 0;

-- epss_scores: one row per CVE, the FIRST.org EPSS exploit-probability
-- score. Deliberately NOT tenant-scoped, the same considered exception
-- osv_vulnerabilities documents: a CVE's score is the same fact for every
-- tenant. The table is reproducible from the public feed, so it can be left
-- out of a backup; the next sync refills it.
--
-- score_date is the feed's own date. Each row keeps its own, so a CVE that
-- drops out of a later feed is kept with the date it was last scored.
--
-- Nearly every row is rewritten by each daily sync. Free room on each page
-- lets those updates stay on the page: measured over three consecutive days,
-- fillfactor 70 ran about 30 to 45% faster than the default, wrote 25 to 40%
-- less WAL, and kept the table within 2x its first-load size.
CREATE TABLE epss_scores (
    cve_id      text             NOT NULL,
    probability double precision NOT NULL CHECK (probability BETWEEN 0 AND 1),
    percentile  double precision NOT NULL CHECK (percentile  BETWEEN 0 AND 1),
    score_date  date             NOT NULL,
    PRIMARY KEY (cve_id)
) WITH (fillfactor = 70);

-- epss_sync_state: a single row, id = true. score_date is the date of the
-- last feed applied (null before the first sync).
CREATE TABLE epss_sync_state (
    id                   boolean     PRIMARY KEY DEFAULT true CHECK (id),
    score_date           date,
    model_version        text        NOT NULL DEFAULT '',
    row_count            integer     NOT NULL DEFAULT 0,
    last_success_at      timestamptz,
    last_attempt_at      timestamptz,
    consecutive_failures integer     NOT NULL DEFAULT 0,
    last_error           text        NOT NULL DEFAULT ''
);

INSERT INTO epss_sync_state (id) VALUES (true) ON CONFLICT DO NOTHING;
