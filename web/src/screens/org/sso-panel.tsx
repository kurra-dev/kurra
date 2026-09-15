import { useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { APIError } from "@/lib/api";
import {
  useEntitlements,
  useSSOConnections,
  useCreateSSOConnection,
  useDeleteSSOConnection,
} from "@/lib/queries/org";
import { useRoles } from "@/lib/queries/roles";
import type { SSOProtocol } from "@/lib/types";
import { ROLES } from "@/lib/types";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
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

export function SSOPanel({ orgID }: { orgID: string }) {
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
