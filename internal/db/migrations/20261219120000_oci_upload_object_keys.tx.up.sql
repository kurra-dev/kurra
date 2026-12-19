SET statement_timeout = 0;

-- Where an upload session's bytes are. chunk_keys lists the objects of its
-- committed chunks in order; NULL with chunks stored means their keys derive
-- from the session id and the chunk's number, as they did before. object_keys
-- lists every object a request of the session was about to write, so that a
-- session that is abandoned leaves none behind.
ALTER TABLE oci_uploads ADD COLUMN chunk_keys text[];
ALTER TABLE oci_uploads ADD COLUMN object_keys text[] NOT NULL DEFAULT '{}';
