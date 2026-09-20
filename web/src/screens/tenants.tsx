import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Database, Users } from "lucide-react";

import { useAuth, signOut } from "@/lib/auth";
import {
  useOrgTenants,
  useCreateOrgTenant,
  useUpdateOrgTenant,
  useDeleteOrgTenant,
} from "@/lib/queries/org-tenants";
import { APIError } from "@/lib/api";
import type { Tenant } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { TypeToConfirmDialog } from "@/components/type-to-confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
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

// Org-scoped tenant CRUD — mirrors internal/api's organizations/{org_id}/
// tenants routes (listOrgTenantsHandler/createOrgTenantHandler/
// updateOrgTenantHandler/deleteOrgTenantHandler). Deliberately its own
// screen rather than a panel on screens/org: unlike that screen's
// enterprise-gated RBAC/SSO panels, tenant management is core OSS
// functionality, and a full list+create+rename+delete table earns its
// own page the way Users/RBAC/Upstreams each do for their own resource.
export function Tenants() {
  const { me } = useAuth();
  const tenants = useOrgTenants(me.organization.id);
  const [dialogOpen, setDialogOpen] = useState(false);

  return (
    <div>
      <PageHeader
        title="Tenants"
        subtitle={`Every tenant in ${me.organization.name}.`}
        action={
          <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
            <DialogTrigger asChild>
              <Button>+ New tenant</Button>
            </DialogTrigger>
            <CreateTenantDialog
              orgID={me.organization.id}
              onDone={() => setDialogOpen(false)}
            />
          </Dialog>
        }
      />

      {tenants.isLoading && <Skeleton className="h-40 w-full" />}

      {tenants.data && tenants.data.length === 0 && (
        <EmptyState
          title="No tenants yet"
          description="Create the first tenant to start caching packages for it."
        />
      )}

      {tenants.data && tenants.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Slug</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {tenants.data.map((t) => (
              <TenantRow
                key={t.id}
                tenant={t}
                orgID={me.organization.id}
                isCurrent={t.id === me.tenant.id}
              />
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  );
}

function TenantRow({
  tenant,
  orgID,
  isCurrent,
}: {
  tenant: Tenant;
  orgID: string;
  isCurrent: boolean;
}) {
  const queryClient = useQueryClient();
  const deleteTenant = useDeleteOrgTenant(orgID);
  const [renameOpen, setRenameOpen] = useState(false);

  return (
    <TableRow>
      <TableCell>
        {tenant.name}
        {isCurrent && (
          <Badge className="ml-2" variant="outline">
            Current
          </Badge>
        )}
      </TableCell>
      <TableCell className="font-mono text-xs text-text-muted">
        {tenant.slug}
      </TableCell>
      <TableCell className="text-right">
        <div className="flex justify-end gap-2">
          <Dialog open={renameOpen} onOpenChange={setRenameOpen}>
            <DialogTrigger asChild>
              <Button
                variant="outline"
                size="sm"
                aria-label={`Rename ${tenant.name}`}
              >
                Rename
              </Button>
            </DialogTrigger>
            <RenameTenantDialog
              orgID={orgID}
              tenant={tenant}
              onDone={() => setRenameOpen(false)}
            />
          </Dialog>
          <TypeToConfirmDialog
            trigger={
              <Button
                variant="destructive"
                size="sm"
                aria-label={`Delete ${tenant.name}`}
              >
                Delete
              </Button>
            }
            title={`Delete ${tenant.name}?`}
            description={
              isCurrent
                ? "This permanently deletes the tenant and everything scoped under it — your own current tenant. There is no undo, and you'll be signed out immediately."
                : "This permanently deletes the tenant and everything scoped under it. There is no undo."
            }
            impact={[
              {
                icon: <Database className="h-3.5 w-3.5" />,
                text: (
                  <b className="text-text">
                    Every upstream, credential, and cached package
                  </b>
                ),
              },
              {
                icon: <Users className="h-3.5 w-3.5" />,
                text: (
                  <>
                    <b className="text-text">Every user&apos;s access</b> to{" "}
                    {tenant.name} specifically
                  </>
                ),
              },
            ]}
            confirmWord={tenant.name}
            confirmLabel="Delete tenant"
            pending={deleteTenant.isPending}
            onConfirm={() =>
              deleteTenant.mutate(tenant.id, {
                onSuccess: () => {
                  if (isCurrent) {
                    signOut(queryClient);
                  } else {
                    toast.success(`Deleted ${tenant.name}`);
                  }
                },
                onError: (err) =>
                  toast.error(
                    err instanceof APIError
                      ? err.message
                      : "Couldn't delete tenant.",
                  ),
              })
            }
          />
        </div>
      </TableCell>
    </TableRow>
  );
}

function CreateTenantDialog({
  orgID,
  onDone,
}: {
  orgID: string;
  onDone: () => void;
}) {
  const createTenant = useCreateOrgTenant(orgID);
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim() || !slug.trim()) {
      setError("Name and slug are both required.");
      return;
    }
    createTenant.mutate(
      { name: name.trim(), slug: slug.trim() },
      {
        onSuccess: () => {
          toast.success(`Created ${name.trim()}`);
          onDone();
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't create tenant.",
          ),
      },
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>New tenant</DialogTitle>
        <DialogDescription>
          Slug is permanent — it can't be changed after creation.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="tenant-create-name">
            Name{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="tenant-create-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Platform Team"
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="tenant-create-slug">
            Slug{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="tenant-create-slug"
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
            placeholder="platform-team"
          />
        </div>
        <DialogFooter>
          <Button type="submit" disabled={createTenant.isPending}>
            {createTenant.isPending ? "Creating…" : "Create tenant"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}

function RenameTenantDialog({
  orgID,
  tenant,
  onDone,
}: {
  orgID: string;
  tenant: Tenant;
  onDone: () => void;
}) {
  const updateTenant = useUpdateOrgTenant(orgID);
  const [name, setName] = useState(tenant.name);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setName(tenant.name);
  }, [tenant.name]);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    updateTenant.mutate(
      { tenantID: tenant.id, name: name.trim() },
      {
        onSuccess: () => {
          toast.success("Tenant renamed");
          onDone();
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't rename tenant.",
          ),
      },
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Rename tenant</DialogTitle>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor={`tenant-rename-${tenant.id}`}>
            Name{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id={`tenant-rename-${tenant.id}`}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <DialogFooter>
          <Button type="submit" disabled={updateTenant.isPending}>
            {updateTenant.isPending ? "Saving…" : "Save"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}
