-- public_endpoint: host embedded in presigned URLs handed to real
-- clients, when it differs from the endpoint kurra itself dials.
-- allow_private_endpoint: an org owner approved this bucket's endpoint
-- resolving to a private (RFC1918/ULA) address; loopback/link-local/
-- metadata stay blocked regardless. See internal/bucket.Bucket.
ALTER TABLE tenant_storage_buckets
    ADD COLUMN public_endpoint text NOT NULL DEFAULT '',
    ADD COLUMN allow_private_endpoint boolean NOT NULL DEFAULT false;
