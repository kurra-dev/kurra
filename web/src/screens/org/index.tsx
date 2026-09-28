import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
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
import { TypeToConfirmDialog } from "@/components/type-to-confirm-dialog";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { OrgVulnerabilityFloorSection } from "@/components/org-vulnerability-floor-section";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { OrgRBACPanel } from "./rbac-panel";
import { SSOPanel } from "./sso-panel";
import { NetworkAllowlistPanel } from "./network-allowlist-panel";
import { WorkloadIdentityPanel } from "./workload-identity-panel";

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
  const canWrite = me.permissions.includes("organizations:write");
  const queryClient = useQueryClient();
  const entitlements = useEntitlements(me.organization.id);
  const tenants = useOrgTenants(me.organization.id);
  const deleteOrganization = useDeleteOrganization(me.organization.id);

  return (
    <div>
      <OrgIdentityPanel orgID={me.organization.id} />

      <div className="grid gap-4 sm:grid-cols-2">
        <EnterprisePanel
          title="Organization level roles"
          description="Owner / Auditor / Member: access across every tenant in the organization."
          unlocked={entitlements.data?.advanced_rbac}
          loading={entitlements.isLoading}
          upsell="Upgrade to assign org-wide roles across all tenants."
        >
          <OrgRBACPanel orgID={me.organization.id} />
        </EnterprisePanel>

        <EnterprisePanel
          title="SSO connections"
          description="SAML or OIDC, one login for the whole organization."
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

      <div className="mt-4">
        <EnterprisePanel
          title="Private network allowlist"
          description="Except specific internal addresses from the default SSRF block, without disabling it entirely."
          unlocked={entitlements.data?.private_network_allowlist}
          loading={entitlements.isLoading}
          upsell="Upgrade to let this deployment reach specific private-network addresses — an internal Artifactory mirror, say — without disabling SSRF protection entirely. Self-hosted only."
        >
          <NetworkAllowlistPanel orgID={me.organization.id} />
        </EnterprisePanel>
      </div>

      <div className="mt-4">
        <EnterprisePanel
          title="CI workload identity"
          description="Let a GitHub Actions, GitLab CI/CD, CircleCI, Buildkite, or Bitbucket Pipelines job exchange its own identity token for a short-lived kurra token, ensuring no long-lived credentials are stored in CI."
          unlocked={entitlements.data?.workload_identity}
          loading={entitlements.isLoading}
          upsell="Upgrade to let CI workflows authenticate without a stored kurra token."
        >
          <WorkloadIdentityPanel orgID={me.organization.id} />
        </EnterprisePanel>
      </div>

      {/* Deleting your own organization cascades to every tenant under it,
          including the one this session is in (see
          org.Store.DeleteOrganization) — the session stops authenticating on
          its next request either way, so success signs out rather than
          refetching anything stale. */}
      {canWrite && (
        <Card className="mt-4 border-danger/40">
          <CardTitle>Danger Zone</CardTitle>
          <CardDescription className="mb-3">
            Permanently deletes the organization, its tenants, and everything
            scoped under them.
          </CardDescription>
          <TypeToConfirmDialog
            trigger={<Button variant="destructive">Delete organization</Button>}
            title={`Delete ${me.organization.name}?`}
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
                      Every upstream, credential, and cached package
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
            confirmWord={me.organization.name}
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
        </Card>
      )}
    </div>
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
      title="Vulnerability Enforcement"
      description="Set a policy that applies across every tenant in this organization."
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
                err instanceof APIError
                  ? err.message
                  : "Couldn't save settings.",
              ),
          });
        }}
        saving={putOrgSettings.isPending}
      />
    </EnterprisePanel>
  );
}

// OrgIdentityPanel is the organization's own record: rename only — the
// delete lives in the Danger Zone card above.
function OrgIdentityPanel({ orgID }: { orgID: string }) {
  const { me } = useAuth();
  // Org settings' nav entry is reachable on org_memberships:write alone
  // (it also hosts the RBAC/SSO panels below) — rename needs the real
  // organizations:write the server checks, which is a separate
  // permission a caller might not hold. Hide it outright rather than
  // showing a button that 403s on click.
  const canWrite = me.permissions.includes("organizations:write");
  const organization = useOrganization(orgID);
  const updateOrganization = useUpdateOrganization(orgID);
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
          err instanceof APIError
            ? err.message
            : "Couldn't rename organization.",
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
            <Button type="submit" disabled={updateOrganization.isPending}>
              {updateOrganization.isPending ? "Saving…" : "Save"}
            </Button>
          )}
        </form>
      )}
    </div>
  );
}
