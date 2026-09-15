import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";

import { useAuth, signOut } from "@/lib/auth";
import { APIError } from "@/lib/api";
import {
  useEntitlements,
  useOrganization,
  useUpdateOrganization,
  useDeleteOrganization,
} from "@/lib/queries/org";
import { PageHeader } from "@/components/page-header";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { EnterprisePanel } from "@/components/enterprise-panel";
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
      <PageHeader title="Org settings" subtitle={me.organization.name} />

      <OrgIdentityPanel orgID={me.organization.id} />

      <div className="grid gap-4 sm:grid-cols-2">
        <EnterprisePanel
          title="Org-level roles"
          description="Owner / Auditor / Member — access across every tenant in the org."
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
  const queryClient = useQueryClient();
  const organization = useOrganization(orgID);
  const updateOrganization = useUpdateOrganization(orgID);
  const deleteOrganization = useDeleteOrganization(orgID);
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
              className="max-w-sm"
            />
          </div>
          <Button type="submit" disabled={updateOrganization.isPending}>
            {updateOrganization.isPending ? "Saving…" : "Save"}
          </Button>
          <ConfirmDeleteDialog
            trigger={
              <Button variant="destructive" className="ml-auto">
                Delete organization
              </Button>
            }
            title="Delete organization"
            description={`This permanently removes ${organization.data?.name ?? "this organization"} and every tenant under it, including your own. You'll be signed out immediately.`}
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
        </form>
      )}
    </div>
  );
}
