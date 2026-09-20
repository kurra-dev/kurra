import { Check, X } from "lucide-react";
import { Link } from "@tanstack/react-router";

import { useAuth } from "@/lib/auth";
import { formatBytes } from "@/lib/utils";
import { useTenantUsage } from "@/lib/queries/usage";
import { useUpstreams } from "@/lib/queries/upstreams";
import { useTokens } from "@/lib/queries/tokens";
import { useEntitlements } from "@/lib/queries/org";
import { useOrgTenants } from "@/lib/queries/org-tenants";
import type { Entitlements } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// Human-facing catalog for entitlementsResponse's feature booleans — see
// internal/entitlement.Feature's doc for what each one actually gates.
// Keyed by the same JSON field the API returns, so a feature added there
// only needs a row added here, not a new lookup mechanism.
const FEATURE_CATALOG: {
  key: keyof Entitlements;
  label: string;
  description: string;
}[] = [
  {
    key: "sso",
    label: "Single sign-on",
    description: "SAML/OIDC login for org members.",
  },
  {
    key: "advanced_rbac",
    label: "Advanced RBAC",
    description: "Org-level roles and per-upstream access control.",
  },
  {
    key: "custom_roles",
    label: "Custom roles",
    description: "Tenant-defined permission bundles.",
  },
  {
    key: "artifact_governance",
    label: "Artifact governance",
    description: "Manual block/quarantine overrides on packages.",
  },
  {
    key: "advisory_quarantine",
    label: "Automatic advisory quarantine",
    description: "Auto-quarantine driven by upstream advisory data.",
  },
  {
    key: "osv_proactive_sync",
    label: "Proactive vulnerability sync",
    description: "Background OSV ingestion, ahead of pull-through traffic.",
  },
  {
    key: "typosquat_detection",
    label: "Typosquat detection",
    description: "Fast-path name-abuse detection on package requests.",
  },
  {
    key: "sbom",
    label: "SBOM generation",
    description: "Automatic SBOM generation for docker/helm artifacts.",
  },
  {
    key: "private_registry",
    label: "Private registry",
    description: "Publish your own packages through kurra (npm, Helm).",
  },
  {
    key: "distributed_runtime",
    label: "Distributed rate limiting",
    description: "HA-correct rate limiting and quota tracking across replicas.",
  },
];

export function Usage() {
  const { me } = useAuth();
  const usage = useTenantUsage(me.tenant.id);
  const upstreams = useUpstreams(me.tenant.id);
  const tokens = useTokens(me.tenant.id);
  const entitlements = useEntitlements(me.organization.id);
  // Org-scoped, not tenant-scoped — max_tenants caps the whole
  // organization's tenant count, same as OrgSettings.dc.html's
  // "Tenants: N of M used" row.
  const orgTenants = useOrgTenants(me.organization.id);

  const upstreamCount = upstreams.data?.length ?? 0;
  const maxUpstreams = me.tenant.max_upstreams;
  const pct =
    maxUpstreams > 0
      ? Math.min(100, Math.round((upstreamCount / maxUpstreams) * 100))
      : 0;

  const tenantCount = orgTenants.data?.length ?? 0;
  const maxTenants = entitlements.data?.max_tenants ?? 0;
  const tenantPct =
    maxTenants > 0
      ? Math.min(100, Math.round((tenantCount / maxTenants) * 100))
      : 0;

  return (
    <div>
      <PageHeader
        title="Usage & entitlements"
        subtitle="How close this tenant is to its plan limits, and what it's actually using."
      />

      {maxTenants > 0 && (
        <Card className="mb-6 max-w-md">
          <CardTitle>Tenants</CardTitle>
          <div className="mt-1 flex items-baseline justify-between text-sm">
            <span>
              {tenantCount} of {maxTenants} used
            </span>
            <Link
              to="/tenants"
              className="text-accent underline underline-offset-2 hover:text-accent-hover"
            >
              Manage tenants →
            </Link>
          </div>
          <div
            className="mt-2 h-2 overflow-hidden rounded-full bg-surface-alt"
            role="img"
            aria-label={`${tenantCount} of ${maxTenants} tenants used`}
          >
            <div
              className="h-full bg-accent"
              style={{ width: `${tenantPct}%` }}
            />
          </div>
        </Card>
      )}

      {maxUpstreams > 0 && (
        <Card className="mb-6 max-w-md">
          <CardTitle>Upstreams</CardTitle>
          <div className="mt-1 flex items-baseline justify-between text-sm">
            <span>
              {upstreamCount} of {maxUpstreams} used
            </span>
          </div>
          {/* Text equivalent alongside the bar, not color/fill alone — see
              the functional design §4.1's Usage & entitlements row. */}
          <div
            className="mt-2 h-2 overflow-hidden rounded-full bg-surface-alt"
            role="img"
            aria-label={`${upstreamCount} of ${maxUpstreams} upstreams used`}
          >
            <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
          </div>
        </Card>
      )}

      <Card className="mb-6 max-w-md">
        <CardTitle>Active tokens</CardTitle>
        <div className="mt-1 flex items-baseline justify-between text-sm">
          {tokens.isLoading ? (
            <Skeleton className="h-5 w-16" />
          ) : (
            <span>{tokens.data?.length ?? 0} active</span>
          )}
          <Link
            to="/tokens"
            className="text-accent underline underline-offset-2 hover:text-accent-hover"
          >
            Manage tokens →
          </Link>
        </div>
      </Card>

      <Card className="mb-6">
        <CardTitle>Entitlements</CardTitle>
        <CardDescription className="mb-3">
          What this organization's license currently enables.
        </CardDescription>
        {entitlements.isLoading && <Skeleton className="h-48 w-full" />}
        {entitlements.data && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Feature</TableHead>
                <TableHead>Included</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {FEATURE_CATALOG.map((feature) => {
                const enabled = Boolean(entitlements.data[feature.key]);
                return (
                  <TableRow key={feature.key}>
                    <TableCell>
                      <div className="font-medium text-text">
                        {feature.label}
                      </div>
                      <div className="text-xs text-text-muted">
                        {feature.description}
                      </div>
                    </TableCell>
                    <TableCell>
                      {enabled ? (
                        <span
                          className="inline-flex items-center gap-1.5 text-sm font-medium text-success"
                          aria-label={`${feature.label}: included`}
                        >
                          <Check className="h-4 w-4" aria-hidden="true" />
                          Included
                        </span>
                      ) : (
                        <span
                          className="inline-flex items-center gap-1.5 text-sm text-text-muted"
                          aria-label={`${feature.label}: not included`}
                        >
                          <X className="h-4 w-4" aria-hidden="true" />
                          Not included
                        </span>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Card>

      <Card>
        <CardTitle className="mb-3">Requests by ecosystem</CardTitle>
        {usage.isLoading && <Skeleton className="h-32 w-full" />}
        {usage.data && usage.data.length === 0 && (
          <p className="text-sm text-text-muted">No traffic recorded yet.</p>
        )}
        {usage.data && usage.data.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Ecosystem</TableHead>
                <TableHead>Requests</TableHead>
                <TableHead>Cache hits</TableHead>
                <TableHead>Bytes served</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {usage.data.map((c) => (
                <TableRow key={c.ecosystem}>
                  <TableCell>{c.ecosystem}</TableCell>
                  <TableCell>{c.request_count.toLocaleString()}</TableCell>
                  <TableCell>{c.cache_hit_count.toLocaleString()}</TableCell>
                  <TableCell>{formatBytes(c.bytes_served)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>
    </div>
  );
}
