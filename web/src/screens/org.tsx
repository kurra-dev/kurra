import { useState } from "react";
import { Lock } from "lucide-react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { APIError } from "@/lib/api";
import {
  useEntitlements,
  useOrgMemberships,
  useAddOrgMembership,
  useRemoveOrgMembership,
  useSSOConnections,
  useCreateSSOConnection,
  useDeleteSSOConnection,
} from "@/lib/queries/org";
import type { OrgRole, Role, SSOProtocol } from "@/lib/types";
import { ROLES } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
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

function EnterprisePanel({
  title,
  description,
  unlocked,
  loading,
  upsell,
  children,
}: {
  title: string;
  description: string;
  unlocked?: boolean;
  loading: boolean;
  upsell: string;
  children: React.ReactNode;
}) {
  return (
    <Card className="relative overflow-hidden">
      <CardTitle className="flex items-center gap-2">
        {title}
        <span className="rounded-full border border-border-strong bg-surface-alt px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-text-muted">
          Enterprise
        </span>
      </CardTitle>
      <CardDescription className="mb-3">{description}</CardDescription>

      {loading && <Skeleton className="h-24 w-full" />}

      {!loading && unlocked && children}

      {!loading && !unlocked && (
        <div
          aria-disabled="true"
          className="flex flex-col items-center gap-2 rounded-[var(--radius)] border border-dashed border-border bg-surface-alt px-4 py-8 text-center"
        >
          <Lock className="h-5 w-5 text-text-muted" aria-hidden="true" />
          <p className="text-sm text-text-muted">
            <b className="text-text">Enterprise feature.</b> {upsell}
          </p>
          <Button size="sm" variant="outline" className="mt-1" asChild>
            <a
              href="https://kurra.dev/pricing"
              target="_blank"
              rel="noreferrer"
            >
              View plans
            </a>
          </Button>
        </div>
      )}
    </Card>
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
              <TableRow key={m.UserID}>
                <TableCell className="font-mono text-xs">{m.UserID}</TableCell>
                <TableCell className="capitalize">{m.Role}</TableCell>
                <TableCell className="text-right">
                  <ConfirmDeleteDialog
                    trigger={
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={`Remove org role for ${m.UserID}`}
                      >
                        Remove
                      </Button>
                    }
                    title="Remove org-level role"
                    description={`This removes ${m.UserID}'s org-wide ${m.Role} role. Their tenant-level roles are untouched.`}
                    confirmLabel="Remove"
                    pending={removeMembership.isPending}
                    onConfirm={() =>
                      removeMembership.mutate(m.UserID, {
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
  const [role, setRole] = useState<OrgRole>("member");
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
              <SelectItem value="member">
                Member — same as an ordinary tenant admin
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
              <TableRow key={c.ID}>
                <TableCell className="uppercase">{c.Protocol}</TableCell>
                <TableCell>{c.DefaultRole}</TableCell>
                <TableCell className="text-right">
                  <ConfirmDeleteDialog
                    trigger={
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={`Delete ${c.Protocol} connection`}
                      >
                        Delete
                      </Button>
                    }
                    title="Delete SSO connection"
                    description={`This removes the ${c.Protocol.toUpperCase()} connection. Anyone who signs in through it won't be able to until it's reconfigured.`}
                    confirmLabel="Delete"
                    pending={deleteConnection.isPending}
                    onConfirm={() =>
                      deleteConnection.mutate(c.ID, {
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
  const createConnection = useCreateSSOConnection(orgID);
  const [protocol, setProtocol] = useState<SSOProtocol>("oidc");
  const [defaultTenantID, setDefaultTenantID] = useState("");
  const [defaultRole, setDefaultRole] = useState<Role>("member");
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
          <Label htmlFor="sso-default-role">Default role</Label>
          <Select
            value={defaultRole}
            onValueChange={(v) => setDefaultRole(v as Role)}
          >
            <SelectTrigger id="sso-default-role">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {ROLES.map((r) => (
                <SelectItem key={r} value={r}>
                  {r}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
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
