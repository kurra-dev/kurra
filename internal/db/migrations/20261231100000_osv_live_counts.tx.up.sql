SET statement_timeout = 0;

-- How many osv_vulnerabilities rows are live (not withdrawn), kept by the
-- triggers below so a reader never counts the table. The count is split over
-- 16 slots, each writer adding to the one its backend picks, so concurrent
-- sync batches don't queue on one row; the total is the sum.
CREATE TABLE osv_live_counts (
    slot smallint PRIMARY KEY CHECK (slot BETWEEN 0 AND 15),
    live bigint NOT NULL DEFAULT 0
);

INSERT INTO osv_live_counts (slot) SELECT generate_series(0, 15);

CREATE FUNCTION osv_live_counts_add(delta bigint) RETURNS void AS $$
BEGIN
    IF delta <> 0 THEN
        UPDATE osv_live_counts SET live = live + delta WHERE slot = pg_backend_pid() % 16;
    END IF;
END;
$$ LANGUAGE plpgsql;

CREATE FUNCTION osv_live_counts_on_write() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        PERFORM osv_live_counts_add((SELECT count(*) FROM new_rows WHERE withdrawn_at IS NULL));
    ELSIF TG_OP = 'UPDATE' THEN
        PERFORM osv_live_counts_add(
            (SELECT count(*) FROM new_rows WHERE withdrawn_at IS NULL)
          - (SELECT count(*) FROM old_rows WHERE withdrawn_at IS NULL));
    ELSE
        PERFORM osv_live_counts_add(-(SELECT count(*) FROM old_rows WHERE withdrawn_at IS NULL));
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE FUNCTION osv_live_counts_on_truncate() RETURNS trigger AS $$
BEGIN
    UPDATE osv_live_counts SET live = 0;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

-- A trigger with transition tables takes one event.
CREATE TRIGGER osv_live_counts_insert AFTER INSERT ON osv_vulnerabilities
    REFERENCING NEW TABLE AS new_rows
    FOR EACH STATEMENT EXECUTE FUNCTION osv_live_counts_on_write();
CREATE TRIGGER osv_live_counts_update AFTER UPDATE ON osv_vulnerabilities
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT EXECUTE FUNCTION osv_live_counts_on_write();
CREATE TRIGGER osv_live_counts_delete AFTER DELETE ON osv_vulnerabilities
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT EXECUTE FUNCTION osv_live_counts_on_write();
CREATE TRIGGER osv_live_counts_truncate AFTER TRUNCATE ON osv_vulnerabilities
    FOR EACH STATEMENT EXECUTE FUNCTION osv_live_counts_on_truncate();

-- Creating the triggers locked out writers until this transaction commits,
-- so the starting count misses nothing.
UPDATE osv_live_counts
   SET live = (SELECT count(*) FROM osv_vulnerabilities WHERE withdrawn_at IS NULL)
 WHERE slot = 0;
