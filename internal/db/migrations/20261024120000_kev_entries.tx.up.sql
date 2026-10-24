SET statement_timeout = 0;

-- kev_entries: one row per CVE on CISA's Known Exploited Vulnerabilities
-- catalogue. Deliberately NOT tenant-scoped, the same considered exception
-- osv_vulnerabilities documents: whether a CVE is exploited is the same fact
-- for every tenant. The table is reproducible from the public catalogue, so
-- it can be left out of a backup; the next sync refills it.
--
-- A sync replaces the whole set: an entry CISA removes is deleted here too,
-- so it stops showing as exploited.
CREATE TABLE kev_entries (
    cve_id             text    NOT NULL,
    vendor_project     text    NOT NULL DEFAULT '',
    product            text    NOT NULL DEFAULT '',
    vulnerability_name text    NOT NULL DEFAULT '',
    required_action    text    NOT NULL DEFAULT '',
    date_added         date    NOT NULL,
    due_date           date,
    known_ransomware   boolean NOT NULL DEFAULT false,
    reference_urls     text[]  NOT NULL DEFAULT '{}',
    PRIMARY KEY (cve_id)
);

-- kev_sync_state: a single row, id = true. date_released is the catalogue's
-- own release time (null before the first sync).
CREATE TABLE kev_sync_state (
    id              boolean     PRIMARY KEY DEFAULT true CHECK (id),
    date_released   timestamptz,
    row_count       integer     NOT NULL DEFAULT 0,
    last_success_at timestamptz,
    last_attempt_at timestamptz,
    last_error      text        NOT NULL DEFAULT ''
);

INSERT INTO kev_sync_state (id) VALUES (true) ON CONFLICT DO NOTHING;
