SET statement_timeout = 0;

-- Names an administrator accepted shadowing a public package with: the
-- publish and reservation guardrail does not probe or refuse them for the
-- tenant. name_key is the ecosystem's normalised name (Maven:
-- groupId:artifactId), as in ever_hosted_names.
CREATE TABLE shadow_public_overrides (
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ecosystem    text NOT NULL,
    name_key     text NOT NULL CHECK (name_key <> ''),
    override_by  text NOT NULL,
    override_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, ecosystem, name_key)
);
