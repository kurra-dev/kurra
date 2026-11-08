SET statement_timeout = 0;

-- Who set a manual block (a user id), and who or what moved an entry out of
-- active: resolved_by is the actor (a user id, or a service principal or
-- token reference) whose action it was, NULL when the system did it;
-- resolution is why. All NULL on rows written before they were recorded.
ALTER TABLE blocked_artifacts
    ADD COLUMN blocked_by  text,
    ADD COLUMN resolved_by text,
    ADD COLUMN resolution  text CHECK (resolution IN ('block_removed', 'exception', 'recheck', 'release_age'));
