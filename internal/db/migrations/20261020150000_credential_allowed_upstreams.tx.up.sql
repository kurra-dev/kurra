SET statement_timeout = 0;

-- URL prefixes a credential may be sent to. A registry's upstream_url must
-- equal one or lie below it. Existing credentials are bound to exactly the
-- upstream URLs of the registries that reference them, in any state; one no
-- registry references starts empty and must be bound, with its secret,
-- before it can be attached.
ALTER TABLE registry_credentials
    ADD COLUMN allowed_upstreams text[] NOT NULL DEFAULT '{}';

UPDATE registry_credentials c
   SET allowed_upstreams = COALESCE((
        SELECT array_agg(DISTINCT rtrim(r.upstream_url, '/'))
          FROM registries r
         WHERE r.tenant_id = c.tenant_id
           AND r.upstream_credential_id = c.id
           AND r.upstream_url IS NOT NULL), '{}');
