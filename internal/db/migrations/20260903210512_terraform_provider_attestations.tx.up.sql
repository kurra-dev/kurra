SET statement_timeout = 0;

-- Records a Terraform provider archive's SHA256SUMS+GPG signature
-- verification (internal/registry/terraform's Adapter.Fetch, gated
-- before an archive is ever cached/served — see the package's doc
-- comment) so internal/api/artifacts.go's Attestations field can report
-- something other than "not available". Only a passing verification is
-- ever recorded: a failing one makes Fetch return an error, which blocks
-- the archive from being cached at all — there's nothing to persist a
-- failure record against. status is still a column, not a hardcoded
-- constant, so a future ecosystem/check that can record a failure
-- doesn't need a schema change.
CREATE TABLE terraform_provider_attestations (
    id              bigserial PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    namespace       text NOT NULL,
    type            text NOT NULL,
    version         text NOT NULL,
    platform        text NOT NULL,
    status          text NOT NULL DEFAULT 'verified',
    key_fingerprint text NOT NULL,
    verified_at     timestamptz NOT NULL
);

CREATE UNIQUE INDEX terraform_provider_attestations_identity_key ON terraform_provider_attestations
    (tenant_id, namespace, type, version, platform);
