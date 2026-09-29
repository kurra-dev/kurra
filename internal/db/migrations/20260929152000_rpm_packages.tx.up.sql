SET statement_timeout = 0;

-- A tenant's own published RPM packages, scoped to one specific
-- Kind=="published" rpm_upstreams row — see enterprise/rpmpackage and
-- the RPM ecosystem design.
--
-- Unlike composer_packages/go_module_versions (grouped by package name,
-- with a child table for versions — Composer's p2 protocol and GOPROXY
-- both group that way), RPM's own primary.xml is a flat list of NEVRA
-- entries: every name+epoch+version+release+arch combination is its own
-- <package> element, not a member of a "versions" array under one
-- parent. So this is a single flat table, not a package/version split —
-- it maps onto the wire format directly instead of introducing a
-- grouping the protocol itself doesn't have.
--
-- Real FK to rpm_upstreams (not the polymorphic upstream_credentials
-- shape) for the same reason composer_packages has one to
-- composer_upstreams: this table only ever belongs to one ecosystem's
-- upstream table.
CREATE TABLE rpm_packages (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id    uuid NOT NULL REFERENCES rpm_upstreams(id) ON DELETE CASCADE,
    name           text NOT NULL,
    epoch          integer NOT NULL DEFAULT 0,
    version        text NOT NULL,
    release        text NOT NULL,
    arch           text NOT NULL,
    summary        text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    license        text NOT NULL DEFAULT '',
    build_time     timestamptz,
    size_installed bigint NOT NULL DEFAULT 0,
    -- provides/requires are each a JSON array of {name, flags, epoch,
    -- version, release} objects extracted from the uploaded .rpm's own
    -- header at upload time (enterprise/rpmpublish uses
    -- github.com/cavaliergopher/rpm for this) — served back directly
    -- into the synthesized primary.xml's rpm:provides/rpm:requires
    -- elements on every read, same "extract once at upload" convention
    -- as Go modules' go_mod_content / Composer's composer_json.
    provides       jsonb NOT NULL DEFAULT '[]',
    requires       jsonb NOT NULL DEFAULT '[]',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (upstream_id, name, epoch, version, release, arch)
);

CREATE INDEX idx_rpm_packages_tenant ON rpm_packages(tenant_id);
CREATE INDEX idx_rpm_packages_upstream ON rpm_packages(upstream_id);
