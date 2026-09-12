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
  useOrgMemberships,
  useAddOrgMembership,
  useRemoveOrgMembership,
  useSSOConnections,
  useCreateSSOConnection,
  useDeleteSSOConnection,
} from "@/lib/queries/org";
import { useRoles } from "@/lib/queries/roles";
import type { OrgRole, SSOProtocol } from "@/lib/types";
import { ROLES } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import {
  Dialog,
  DialogTrigger,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";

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

function OrgRBACPanel({ orgID }: { orgID: string }) {
  const memberships = useOrgMemberships(orgID, true);
  const removeMembership = useRemoveOrgMembership(orgID);
  const [dialogOpen, setDialogOpen] = useState(false);

  return (
    <div>
      {memberships.isLoading && <Skeleton className="h-24 w-full" />}

      {memberships.data && memberships.data.length === 0 && (
        <EmptyState
          title="No org-level roles granted yet"
          description="Grant the first Owner role to get started."
        />
      )}

      {memberships.data && memberships.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>User ID</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {memberships.data.map((m) => (
              <TableRow key={m.user_id}>
                <TableCell className="font-mono text-xs">
                  {m.user_id}
                </TableCell>
                <TableCell className="capitalize">{m.role}</TableCell>
                <TableCell className="text-right">
                  <ConfirmDeleteDialog
                    trigger={
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={`Remove org role for ${m.user_id}`}
                      >
                        Remove
                      </Button>
                    }
                    title="Remove org-level role"
                    description={`This removes ${m.user_id}'s org-wide ${m.role} role. Their tenant-level roles are untouched.`}
                    confirmLabel="Remove"
                    pending={removeMembership.isPending}
                    onConfirm={() =>
                      removeMembership.mutate(m.user_id, {
                        onSuccess: () => toast.success("Org role removed"),
                        onError: (err) =>
                          toast.error(
                            `Couldn't remove role: ${(err as Error).message}`,
                          ),
                      })
                    }
                  />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogTrigger asChild>
          <Button size="sm" className="mt-3">
            + Grant org role
          </Button>
        </DialogTrigger>
        <AddOrgRoleDialog orgID={orgID} onDone={() => setDialogOpen(false)} />
      </Dialog>
    </div>
  );
}

function AddOrgRoleDialog({
  orgID,
  onDone,
}: {
  orgID: string;
  onDone: () => void;
}) {
  const addMembership = useAddOrgMembership(orgID);
  const [userID, setUserID] = useState("");
  const [role, setRole] = useState<OrgRole>("viewer");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!userID) {
      setError("User ID is required.");
      return;
    }
    addMembership.mutate(
      { userID, role },
      {
        onSuccess: () => {
          toast.success("Org role granted");
          onDone();
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't grant role.",
          ),
      },
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Grant org role</DialogTitle>
        <DialogDescription>
          Find a user&apos;s ID from any tenant&apos;s Users screen —
          there&apos;s no cross-tenant user picker yet.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="org-role-user-id">
            User ID{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="org-role-user-id"
            value={userID}
            onChange={(e) => setUserID(e.target.value)}
            placeholder="uuid"
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="org-role-role">Role</Label>
          <Select value={role} onValueChange={(v) => setRole(v as OrgRole)}>
            <SelectTrigger id="org-role-role">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="owner">Owner — full org control</SelectItem>
              <SelectItem value="auditor">
                Auditor — read-only, cross-tenant
              </SelectItem>
              <SelectItem value="viewer">
                Viewer — same as an ordinary tenant admin, read-only
              </SelectItem>
            </SelectContent>
          </Select>
        </div>
        <DialogFooter>
          <Button type="submit" disabled={addMembership.isPending}>
            {addMembership.isPending ? "Granting…" : "Grant role"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}

function SSOPanel({ orgID }: { orgID: string }) {
  const connections = useSSOConnections(orgID, true);
  const deleteConnection = useDeleteSSOConnection(orgID);
  const [dialogOpen, setDialogOpen] = useState(false);

  return (
    <div>
      {connections.isLoading && <Skeleton className="h-24 w-full" />}

      {connections.data && connections.data.length === 0 && (
        <EmptyState
          title="No SSO connection configured yet"
          description="Add a SAML or OIDC connection to enable it."
        />
      )}

      {connections.data && connections.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Protocol</TableHead>
              <TableHead>Default role</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {connections.data.map((c) => (
              <TableRow key={c.id}>
                <TableCell className="uppercase">{c.protocol}</TableCell>
                <TableCell>{c.default_role}</TableCell>
                <TableCell className="text-right">
                  <ConfirmDeleteDialog
                    trigger={
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={`Delete ${c.protocol} connection`}
                      >
                        Delete
                      </Button>
                    }
                    title="Delete SSO connection"
                    description={`This removes the ${c.protocol.toUpperCase()} connection. Anyone who signs in through it won't be able to until it's reconfigured.`}
                    confirmLabel="Delete"
                    pending={deleteConnection.isPending}
                    onConfirm={() =>
                      deleteConnection.mutate(c.id, {
                        onSuccess: () =>
                          toast.success("SSO connection deleted"),
                        onError: (err) =>
                          toast.error(
                            `Couldn't delete connection: ${(err as Error).message}`,
                          ),
                      })
                    }
                  />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogTrigger asChild>
          <Button size="sm" className="mt-3">
            + Add connection
          </Button>
        </DialogTrigger>
        <AddSSOConnectionDialog
          orgID={orgID}
          onDone={() => setDialogOpen(false)}
        />
      </Dialog>
    </div>
  );
}

function AddSSOConnectionDialog({
  orgID,
  onDone,
}: {
  orgID: string;
  onDone: () => void;
}) {
  const { me } = useAuth();
  const createConnection = useCreateSSOConnection(orgID);
  const entitlements = useEntitlements(orgID);
  // This admin's own current tenant's custom roles — the only tenant a
  // session can list roles for (listRolesHandler's SameAdminTenant
  // check), regardless of which tenant Default tenant ID above actually
  // names. See the Select's own hint text.
  const roles = useRoles(me.tenant.id, !!entitlements.data?.custom_roles);
  const customRoleNames = (roles.data ?? [])
    .filter((r) => !r.is_system)
    .map((r) => r.name)
    .sort((a, b) => a.localeCompare(b));
  const [protocol, setProtocol] = useState<SSOProtocol>("oidc");
  const [defaultTenantID, setDefaultTenantID] = useState("");
  const [defaultRole, setDefaultRole] = useState<string>("member");
  const [oidcIssuer, setOidcIssuer] = useState("");
  const [oidcClientID, setOidcClientID] = useState("");
  const [oidcClientSecret, setOidcClientSecret] = useState("");
  const [samlSSOURL, setSamlSSOURL] = useState("");
  const [samlEntityID, setSamlEntityID] = useState("");
  const [samlCert, setSamlCert] = useState("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!defaultTenantID) {
      setError(
        "Default tenant ID is required — where a new user provisioned through this connection lands.",
      );
      return;
    }
    createConnection.mutate(
      {
        protocol,
        default_tenant_id: defaultTenantID,
        default_role: defaultRole,
        ...(protocol === "oidc"
          ? {
              oidc_issuer: oidcIssuer,
              oidc_client_id: oidcClientID,
              oidc_client_secret: oidcClientSecret,
            }
          : {
              saml_idp_sso_url: samlSSOURL,
              saml_idp_entity_id: samlEntityID,
              saml_idp_cert_pem: samlCert,
            }),
      },
      {
        onSuccess: () => {
          toast.success("SSO connection added");
          onDone();
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't add connection.",
          ),
      },
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Add SSO connection</DialogTitle>
        <DialogDescription>
          Find a tenant&apos;s ID from its Settings screen.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}

        <div className="space-y-1.5">
          <Label htmlFor="sso-protocol">Protocol</Label>
          <Select
            value={protocol}
            onValueChange={(v) => setProtocol(v as SSOProtocol)}
          >
            <SelectTrigger id="sso-protocol">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="oidc">OIDC</SelectItem>
              <SelectItem value="saml">SAML</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="sso-default-tenant">
            Default tenant ID{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="sso-default-tenant"
            value={defaultTenantID}
            onChange={(e) => setDefaultTenantID(e.target.value)}
            placeholder="uuid"
          />
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="sso-default-role">
            Default role{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          {/* A free-text input with suggestions, not a closed Select: a
              custom role only resolves within its own tenant (see
              ValidateRoleName), and Default tenant ID above can name any
              tenant in the org, not just this admin's own — so the
              suggestion list (this tenant's roles, the only ones this
              session can list) can't be the only thing typeable here. */}
          <Input
            id="sso-default-role"
            list="sso-default-role-suggestions"
            value={defaultRole}
            onChange={(e) => setDefaultRole(e.target.value)}
            placeholder="e.g. member"
          />
          <datalist id="sso-default-role-suggestions">
            {ROLES.map((r) => (
              <option key={r} value={r} />
            ))}
            {customRoleNames.map((name) => (
              <option key={name} value={name} />
            ))}
          </datalist>
          <p className="text-xs text-text-muted">
            One of the five system roles, or a custom role belonging to{" "}
            <em>Default tenant ID</em> above — suggestions here are only
            {" "}{me.tenant.name}&apos;s own custom roles, the one tenant
            this session can list; typing a different tenant&apos;s
            custom role by its exact name still works.
          </p>
        </div>

        {protocol === "oidc" ? (
          <>
            <div className="space-y-1.5">
              <Label htmlFor="sso-oidc-issuer">Issuer</Label>
              <Input
                id="sso-oidc-issuer"
                value={oidcIssuer}
                onChange={(e) => setOidcIssuer(e.target.value)}
                placeholder="https://idp.example.com"
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sso-oidc-client-id">Client ID</Label>
              <Input
                id="sso-oidc-client-id"
                value={oidcClientID}
                onChange={(e) => setOidcClientID(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sso-oidc-client-secret">Client secret</Label>
              <Input
                id="sso-oidc-client-secret"
                type="password"
                autoComplete="off"
                value={oidcClientSecret}
                onChange={(e) => setOidcClientSecret(e.target.value)}
              />
            </div>
          </>
        ) : (
          <>
            <div className="space-y-1.5">
              <Label htmlFor="sso-saml-sso-url">IdP SSO URL</Label>
              <Input
                id="sso-saml-sso-url"
                value={samlSSOURL}
                onChange={(e) => setSamlSSOURL(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sso-saml-entity-id">IdP entity ID</Label>
              <Input
                id="sso-saml-entity-id"
                value={samlEntityID}
                onChange={(e) => setSamlEntityID(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sso-saml-cert">
                IdP signing certificate (PEM)
              </Label>
              <textarea
                id="sso-saml-cert"
                value={samlCert}
                onChange={(e) => setSamlCert(e.target.value)}
                rows={4}
                className="w-full rounded-[var(--radius)] border border-border-strong bg-surface p-2 font-mono text-xs text-text focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent"
              />
            </div>
          </>
        )}

        <DialogFooter>
          <Button type="submit" disabled={createConnection.isPending}>
            {createConnection.isPending ? "Adding…" : "Add connection"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}
