SET statement_timeout = 0;

-- Where and how a keyless signature's certificate says the index was built,
-- so a manifest it vouches for shows the same provenance. NULL for a key-based
-- signature, and for a row noted before this column.
ALTER TABLE oci_signed_children ADD COLUMN provenance jsonb;
