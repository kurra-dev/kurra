SET statement_timeout = 0;

-- Only the bootstrap token is minted with neither a user nor a service
-- principal behind it. Any other such token lost its owner when the user row
-- was deleted and no longer verifies; revoke it so it is not listed as live.
UPDATE api_tokens SET revoked_at = now()
 WHERE revoked_at IS NULL
   AND created_by IS NULL
   AND service_principal_id IS NULL
   AND name <> 'bootstrap-admin';
