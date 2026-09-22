import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Link } from "@tanstack/react-router";
import { Layers, Database, Users } from "lucide-react";

import { useAuth, signOut } from "@/lib/auth";
import { APIError } from "@/lib/api";
import {
  useEntitlements,
  useOrganization,
  useUpdateOrganization,
  useDeleteOrganization,
  useOrgSettings,
  usePutOrgSettings,
} from "@/lib/queries/org";
import { useOrgTenants } from "@/lib/queries/org-tenants";
import { useUpstreams } from "@/lib/queries/upstreams";
import { PageHeader } from "@/components/page-header";
import { TypeToConfirmDialog } from "@/components/type-to-confirm-dialog";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { EntitlementsFeatureTable } from "@/components/entitlements-feature-table";
import { OrgVulnerabilityFloorSection } from "@/components/org-vulnerability-floor-section";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { OrgRBACPanel } from "./rbac-panel";
import { SSOPanel } from "./sso-panel";

// Org RBAC and SSO connection setup are enterprise-only — reachable from
// nav on every tier, rendering a locked/upsell state on an unlicensed
// deployment rather than a 404 or a hidden nav item. See
// the functional design §3.5 and §4, and OrgSSO.dc.html's own
// licensed/locked toggle. The lock is real (driven by GET
// .../entitlements — entitlement.Static{}-backed, always false in OSS).
//
// The unlocked panels below call the real enterprise/orgrbac and
// enterprise/sso routes (see internal/api's Deps.ExtendRoutes) — those
// only exist on an enterprise-tagged build with a real license, so this
// only ever executes there.
export function Org() {
  const { me } = useAuth();
  const entitlements = useEntitlements(me.organization.id);

  return (
    <div>
      <PageHeader level="panel" title="Org settings" subtitle={me.organization.name} />

      <OrgIdentityPanel orgID={me.organization.id} />

      <EntitlementsPanel orgID={me.organization.id} />

      <div className="grid gap-4 sm:grid-cols-2">
        <EnterprisePanel
          title="Org-level roles"
          description="Owner / Auditor / Member: access across every tenant in the org."
          unlocked={entitlements.data?.advanced_rbac}
          loading={entitlements.isLoading}
          upsell="Upgrade to assign org-wide roles across all tenants."
        >
          <OrgRBACPanel orgID={me.organization.id} />
        </EnterprisePanel>

        <EnterprisePanel
          title="SSO connections"
          description="SAML or OIDC, one login for the whole org."
          unlocked={entitlements.data?.sso}
          loading={entitlements.isLoading}
          upsell="Upgrade to add a SAML or OIDC connection."
        >
          <SSOPanel orgID={me.organization.id} />
        </EnterprisePanel>
      </div>

      <div className="mt-4">
        <VulnerabilityFloorPanel orgID={me.organization.id} />
      </div>
    </div>
  );
}

// EntitlementsPanel is what this organization's license actually
// enables — the two quota rows plus the same Included/Not-included
// feature table Usage & entitlements shows for this one tenant (see
// EntitlementsFeatureTable's doc). Org-wide framing here: tenant count
// against the org's own max_tenants, and the org-wide "upstreams per
// tenant" cap read off the tenant this session happens to be in (every
// tenant in an org shares the same cap — see tenancy.Tenant.MaxUpstreams
// — so there's no "which tenant" ambiguity to resolve).
function EntitlementsPanel({ orgID }: { orgID: string }) {
  const { me } = useAuth();
  const entitlements = useEntitlements(orgID);
  const orgTenants = useOrgTenants(orgID);
  const upstreams = useUpstreams(me.tenant.id);

  const tenantCount = orgTenants.data?.length ?? 0;
  const maxTenants = entitlements.data?.max_tenants ?? 0;
  const tenantPct = maxTenants > 0 ? Math.min(100, Math.round((tenantCount / maxTenants) * 100)) : 0;

  const upstreamCount = upstreams.data?.length ?? 0;
  const maxUpstreams = me.tenant.max_upstreams;
  const upstreamPct =
    maxUpstreams > 0 ? Math.min(100, Math.round((upstreamCount / maxUpstreams) * 100)) : 0;

  return (
    <Card className="mb-4">
      <div className="flex items-center justify-between">
        <CardTitle>Entitlements</CardTitle>
        <Link to="/billing" className="text-sm font-medium text-accent hover:underline">
          View plans →
        </Link>
      </div>
      <CardDescription className="mb-3">
        What this organization is actually paying for.
      </CardDescription>

      {(entitlements.isLoading || orgTenants.isLoading || upstreams.isLoading) && (
        <Skeleton className="h-24 w-full" />
      )}

      {entitlements.data && !orgTenants.isLoading && !upstreams.isLoading && (
        <>
          {(maxTenants > 0 || maxUpstreams > 0) && (
            <div className="mb-4 grid gap-4 sm:grid-cols-2">
              {maxTenants > 0 && (
                <QuotaBar label="Tenants" used={tenantCount} max={maxTenants} pct={tenantPct} />
              )}
              {maxUpstreams > 0 && (
                <QuotaBar
                  label="Upstreams per tenant"
                  used={upstreamCount}
                  max={maxUpstreams}
                  pct={upstreamPct}
                />
              )}
            </div>
          )}
          <EntitlementsFeatureTable entitlements={entitlements.data} />
        </>
      )}
    </Card>
  );
}

// VulnerabilityFloorPanel is the org-wide half of "tune what the
// thresholds are per tenant/org": a tenant with nothing set decides for
// itself, same as today; setting a value here is a floor every tenant
// gets pulled up to at minimum, not a flat pin (internal/tenancy.
// EffectiveSettings' floorMergeSeverity — see its own doc) — a tenant
// already stricter than the floor keeps its own choice. Same entitlement
// gate as AdvisoryQuarantineSection (Tenant Settings' own tenant-facing
// half of this same control), since both read/write the same
// enterprise/advisoryquarantine settings keys, just at different scopes.
function VulnerabilityFloorPanel({ orgID }: { orgID: string }) {
  const entitlements = useEntitlements(orgID);
  const orgSettings = useOrgSettings(orgID);
  const putOrgSettings = usePutOrgSettings(orgID);

  return (
    <EnterprisePanel
      title="Vulnerability enforcement"
      description="Set a policy that applies across every tenant in this organization. A tenant with nothing set here decides for itself, same as today."
      unlocked={entitlements.data?.advisory_quarantine}
      loading={entitlements.isLoading || orgSettings.isLoading}
      upsell="Upgrade to set an org-wide minimum vulnerability-enforcement policy."
    >
      <OrgVulnerabilityFloorSection
        settings={orgSettings.data ?? {}}
        onSave={(next) => {
          putOrgSettings.mutate(next, {
            onError: (err) =>
              toast.error(
                err instanceof APIError ? err.message : "Couldn't save settings.",
              ),
          });
        }}
        saving={putOrgSettings.isPending}
      />
    </EnterprisePanel>
  );
}

// QuotaBar is one "N of M used" row with its progress bar — Tenants and
// Upstreams-per-tenant share this exact shape, each hidden by its caller
// (not here) when max is 0 rather than rendering a meaningless "of 0",
// same guard usage.tsx's own Upstreams card already uses.
function QuotaBar({
  label,
  used,
  max,
  pct,
}: {
  label: string;
  used: number;
  max: number;
  pct: number;
}) {
  return (
    <div>
      <div className="flex items-baseline justify-between text-sm">
        <span className="text-text-muted">{label}</span>
        <span className="font-medium text-text">
          {used} of {max} used
        </span>
      </div>
      <div
        className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-surface-alt"
        role="img"
        aria-label={`${used} of ${max} ${label.toLowerCase()} used`}
      >
        <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

// OrgIdentityPanel is the organization's own record: rename, and a
// danger-zone delete. Deleting your own organization cascades to every
// tenant under it, including your own current one (see
// org.Store.DeleteOrganization) — your session stops authenticating on
// its very next request either way, so a successful delete signs out
// rather than trying to refetch anything stale.
function OrgIdentityPanel({ orgID }: { orgID: string }) {
  const { me } = useAuth();
  // Org settings' nav entry is reachable on org_memberships:write alone
  // (it also hosts the RBAC/SSO panels below) — rename/delete both need
  // the real organizations:write the server checks, which is a separate
  // permission a caller might not hold. Hide both outright rather than
  // showing a button that 403s on click.
  const canWrite = me.permissions.includes("organizations:write");
  const queryClient = useQueryClient();
  const organization = useOrganization(orgID);
  const updateOrganization = useUpdateOrganization(orgID);
  const deleteOrganization = useDeleteOrganization(orgID);
  // Only fetched to populate the delete-confirmation impact list below —
  // real tenant names/count, not a guess at what's about to be destroyed.
  const tenants = useOrgTenants(orgID);
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (organization.data) setName(organization.data.name ?? "");
  }, [organization.data]);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    updateOrganization.mutate(name.trim(), {
      onSuccess: () => toast.success("Organization renamed"),
      onError: (err) =>
        setError(
          err instanceof APIError ? err.message : "Couldn't rename organization.",
        ),
    });
  }

  return (
    <div className="mb-4 rounded-[var(--radius)] border border-border-strong p-4">
      {organization.isLoading ? (
        <Skeleton className="h-9 w-full max-w-sm" />
      ) : (
        <form
          onSubmit={handleSubmit}
          className="flex flex-wrap items-end gap-3"
          noValidate
        >
          {error && (
            <Alert variant="destructive" className="w-full">
              <AlertDescription role="alert">{error}</AlertDescription>
            </Alert>
          )}
          <div className="space-y-1.5">
            <Label htmlFor="org-name">Organization name</Label>
            <Input
              id="org-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={!canWrite}
              className="max-w-sm"
            />
          </div>
          {canWrite && (
            <>
              <Button type="submit" disabled={updateOrganization.isPending}>
                {updateOrganization.isPending ? "Saving…" : "Save"}
              </Button>
              <TypeToConfirmDialog
                trigger={
                  <Button variant="destructive" className="ml-auto">
                    Delete organization
                  </Button>
                }
                title={`Delete ${organization.data?.name ?? "this organization"}?`}
                description="This permanently deletes the organization and everything scoped under it. There is no undo and no recovery window."
                impact={[
                  {
                    icon: <Layers className="h-3.5 w-3.5" />,
                    text: (
                      <>
                        <b className="text-text">
                          {tenants.data?.length ?? "…"} tenant
                          {tenants.data?.length === 1 ? "" : "s"}
                        </b>
                        {tenants.data && tenants.data.length > 0 && (
                          <>: {tenants.data.map((t) => t.name).join(", ")}</>
                        )}
                      </>
                    ),
                  },
                  {
                    icon: <Database className="h-3.5 w-3.5" />,
                    text: (
                      <>
                        <b className="text-text">
                          Every credential and cached package
                        </b>{" "}
                        in each tenant
                      </>
                    ),
                  },
                  {
                    icon: <Users className="h-3.5 w-3.5" />,
                    text: (
                      <b className="text-text">
                        Every user&apos;s access to this organization
                      </b>
                    ),
                  },
                ]}
                confirmWord={organization.data?.name ?? ""}
                confirmLabel="Delete organization"
                pending={deleteOrganization.isPending}
                onConfirm={() =>
                  deleteOrganization.mutate(undefined, {
                    onSuccess: () => signOut(queryClient),
                    onError: (err) =>
                      toast.error(
                        err instanceof APIError
                          ? err.message
                          : "Couldn't delete organization.",
                      ),
                  })
                }
              />
            </>
          )}
        </form>
      )}
    </div>
  );
}
