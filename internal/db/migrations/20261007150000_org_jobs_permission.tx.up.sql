SET statement_timeout = 0;

-- Background job admin permissions. Org-scoped, so only an organization
-- role grants them: owner reads and writes, auditor reads.

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('org_jobs:read', 'View background job queues, jobs and their errors.', 'read', 'org'),
    ('org_jobs:write', 'Retry, cancel or run background jobs, and pause or resume queues.', 'write', 'org');
