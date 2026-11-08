SET statement_timeout = 0;

ALTER TABLE oci_manifest_entries DROP COLUMN ref_digest;
DROP TABLE oci_image_build_info;
