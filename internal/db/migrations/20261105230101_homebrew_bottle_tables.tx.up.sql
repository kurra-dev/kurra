SET statement_timeout = 0;

-- Homebrew bottles, their indexes and the formula metadata they come from.
-- Every table but homebrew_index_tags is deliberately NOT tenant-scoped, the
-- same considered exception osv_vulnerabilities and npm_advisory_cache
-- document: a bottle is public bytes from ghcr.io, identical for every
-- tenant, so these say the same thing whoever asked. What a tenant pulled,
-- and what it is served, stays tenant-scoped (catalog rows, gate decisions,
-- homebrew_index_tags). Nothing here is exposed through a tenant API.

-- One identity per bottle digest. A digest keeps its first identity: a
-- later write that disagrees goes to homebrew_bottle_conflicts instead.
CREATE TABLE homebrew_bottles (
    digest         text PRIMARY KEY CHECK (digest ~ '^sha256:[0-9a-f]{64}$'),
    repository     text NOT NULL,
    formula        text NOT NULL,
    version        text NOT NULL,
    revision       integer NOT NULL DEFAULT 0,
    rebuild        integer NOT NULL DEFAULT 0,
    -- NULL when unknown: a bottle index does not carry it, only the signed
    -- metadata does, and that names current versions only. Like license, the
    -- signed metadata fills it in on a row that lacks it.
    version_scheme integer,
    license        text,
    -- signed_metadata: Homebrew's signed formula metadata. index: a bottle
    -- index kurra fetched from ghcr.io.
    source         text NOT NULL CHECK (source IN ('signed_metadata', 'index')),
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX homebrew_bottles_formula_idx ON homebrew_bottles (formula, version);

-- The platforms a digest is the bottle of: one digest can serve several.
CREATE TABLE homebrew_bottle_tags (
    digest     text NOT NULL REFERENCES homebrew_bottles(digest) ON DELETE CASCADE,
    bottle_tag text NOT NULL,
    PRIMARY KEY (digest, bottle_tag)
);

-- Digests seen with two identities. A digest listed here is refused.
CREATE TABLE homebrew_bottle_conflicts (
    digest      text NOT NULL,
    existing    text NOT NULL,
    attempted   text NOT NULL,
    detected_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (digest, attempted)
);

-- Repository to formula, and the tag of the current version, from the
-- signed formula metadata.
CREATE TABLE homebrew_formulae (
    repository  text PRIMARY KEY,
    formula     text NOT NULL,
    current_tag text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX homebrew_formulae_formula_idx ON homebrew_formulae (formula);

-- Bottle index bodies by content digest, stored only once their bytes hash
-- to the digest ghcr.io named. Removed by a sweep once no tag row has
-- referenced them for a while.
CREATE TABLE homebrew_index_bodies (
    digest     text PRIMARY KEY CHECK (digest ~ '^sha256:[0-9a-f]{64}$'),
    body       bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Which index body each registry was last served for a tag. Tenant-scoped:
-- a registry is only ever served bodies it fetched itself.
CREATE TABLE homebrew_index_tags (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    repository  text NOT NULL,
    tag         text NOT NULL,
    digest      text NOT NULL REFERENCES homebrew_index_bodies(digest),
    etag        text NOT NULL,
    -- When this digest was fetched; a write from an older fetch never
    -- replaces a newer one.
    fetched_at  timestamptz NOT NULL,
    -- When upstream last confirmed it (a 200 or a 304): the stored copy's age.
    verified_at timestamptz NOT NULL,
    PRIMARY KEY (registry_id, repository, tag)
);
CREATE INDEX homebrew_index_tags_tenant_idx ON homebrew_index_tags (tenant_id);
CREATE INDEX homebrew_index_tags_digest_idx ON homebrew_index_tags (digest);

-- The generation of each signed metadata file the deployment serves, so a
-- replica never serves an older one than it last published.
CREATE TABLE homebrew_metadata_generation (
    file          text PRIMARY KEY,
    -- The sha256 of the verified payload: what a generation is. The same
    -- file comes with different ETag and Last-Modified values from
    -- formulae.brew.sh's different origins, so those cannot order it.
    content_digest text NOT NULL CHECK (content_digest ~ '^sha256:[0-9a-f]{64}$'),
    etag          text NOT NULL,
    last_modified timestamptz,
    verified_at   timestamptz NOT NULL DEFAULT now()
);
