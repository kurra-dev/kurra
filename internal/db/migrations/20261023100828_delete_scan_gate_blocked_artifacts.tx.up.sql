SET statement_timeout = 0;

-- The scan gate no longer exists and nothing has ever recorded it, so any row
-- naming it is left over and would be unreadable once the gate is gone.
DELETE FROM blocked_artifacts WHERE gate = 'scan';
