-- The platform-tagged metadata files clients have asked /homebrew/api/ for,
-- deployment-wide, so every replica fetches them before it is asked: brew
-- gives up on a slow first fetch and reads formulae.brew.sh instead.
-- Deployment-wide, not tenant-scoped: the route is unauthenticated and the
-- files are the same for everyone.
CREATE TABLE homebrew_metadata_requests (
    file         text PRIMARY KEY CHECK (file ~ '^internal/(packages|formula|cask)\.[a-z0-9_]+\.jws\.json$'),
    requested_at timestamptz NOT NULL
);
CREATE INDEX homebrew_metadata_requests_requested_at_idx ON homebrew_metadata_requests (requested_at);
