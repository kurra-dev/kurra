SET statement_timeout = 0;

-- Who started an upload session. Its id is the only thing that names it, so
-- another principal of the same tenant that learns the id must not be able to
-- append to it, finish it or read it. Empty for a session that predates the
-- column, which anyone may continue until it finishes or expires.
ALTER TABLE oci_uploads ADD COLUMN actor text NOT NULL DEFAULT '';
