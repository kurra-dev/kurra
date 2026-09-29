SET statement_timeout = 0;

-- Same Group C split as composer_upstreams.kind — see that migration's
-- comment. A "published" RPM upstream serves repodata/packages a tenant
-- uploaded via the admin API (hand-generated, always unsigned — see
-- enterprise/rpmpublish's package doc) instead of proxying anything.
ALTER TABLE rpm_upstreams
    ADD COLUMN kind text NOT NULL DEFAULT 'mirror'
    CONSTRAINT rpm_upstreams_kind_check CHECK (kind IN ('mirror', 'published'));
