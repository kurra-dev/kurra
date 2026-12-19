SET statement_timeout = 0;

-- Without its keys a session cannot be continued: the client starts again.
DELETE FROM oci_uploads WHERE chunk_keys IS NOT NULL;
ALTER TABLE oci_uploads DROP COLUMN object_keys;
ALTER TABLE oci_uploads DROP COLUMN chunk_keys;
