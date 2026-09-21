import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useOrgTenants, useCreateOrgTenant } from "@/lib/queries/org-tenants";
import { APIError } from "@/lib/api";
import { deriveSlug } from "@/lib/slug";
import type { Tenant } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { OrgMemberPicker } from "@/components/org-member-picker";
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
// tenants routes (listOrgTenantsHandler/createOrgTenantHandler). Rename,
// delete, members, bucket, and every other tenant-scoped setting live on
// screens/tenant-settings.tsx (one page per tenant, reached via the row's
// own Settings link below) — this screen is just the list + create.
// Deliberately its own screen rather than a panel on screens/org: unlike
// that screen's enterprise-gated RBAC/SSO panels, tenant management is
// core OSS functionality, and a full list+create table earns its own
// page the way Users/RBAC/Upstreams each do for their own resource.
export function Tenants() {
  const { me } = useAuth();
  const tenants = useOrgTenants(me.organization.id);
  const [dialogOpen, setDialogOpen] = useState(false);

  return (
    <div>
      <PageHeader
        level="panel"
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
  isCurrent,
}: {
  tenant: Tenant;
  isCurrent: boolean;
}) {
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
        <Button asChild variant="outline" size="sm">
          <Link to="/organization/tenants/$tenantId" params={{ tenantId: tenant.id }}>
            Settings
          </Link>
        </Button>
      </TableCell>
    </TableRow>
  );
}

// CreateTenantDialog is two steps in the same dialog: name the tenant,
// then (once it exists) optionally grant some of the org's existing
// members access to it right away — reusing AddOrgMemberDialog's body
// rather than making the admin close this dialog and navigate to the new
// tenant's own Settings page (screens/tenant-settings.tsx) just to add
// the first person. Skippable: bucket/credential setup right after is
// still the expected next step for a genuinely empty tenant (see the
// name field's own help text below) — this just closes the "nobody I
// already know can get in" gap for the common case of standing up a
// tenant for a team that already exists elsewhere in the org.
function CreateTenantDialog({
  orgID,
  onDone,
}: {
  orgID: string;
  onDone: () => void;
}) {
  const { me } = useAuth();
  const createTenant = useCreateOrgTenant(orgID);
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [createdTenant, setCreatedTenant] = useState<Tenant | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    createTenant.mutate(
      { name: name.trim(), slug: deriveSlug(name.trim()) },
      {
        onSuccess: (tenant) => {
          toast.success(`Created ${name.trim()}`);
          setCreatedTenant(tenant);
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't create tenant.",
          ),
      },
    );
  }

  if (createdTenant) {
    return (
      <AddOrgMemberDialog
        orgID={orgID}
        tenant={createdTenant}
        title={`Add members to ${createdTenant.name}?`}
        description="Optional — grant any of your org's existing members access now, or skip and do it later from the tenant's Settings page."
        skipLabel="Skip for now"
        onDone={onDone}
      />
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Create a tenant</DialogTitle>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="tenant-create-name">
            Tenant name{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="tenant-create-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="e.g. QA"
          />
          <p className="text-xs text-text-muted">
            You&apos;ll set up its object storage bucket and first credential
            right after — every new tenant starts empty, same as{" "}
            {me.tenant.name} did.
          </p>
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

// AddOrgMemberDialog is OrgMemberPicker's Dialog chrome (title,
// description, a Done/Skip footer button) — the picker logic itself is
// shared with screens/tenant-settings.tsx's own persistent Members
// section, see components/org-member-picker.tsx's doc.
function AddOrgMemberDialog({
  orgID,
  tenant,
  title,
  description,
  skipLabel = "Done",
  onDone,
}: {
  orgID: string;
  tenant: Tenant;
  title: string;
  description?: string;
  skipLabel?: string;
  onDone: () => void;
}) {
  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
        {description && <DialogDescription>{description}</DialogDescription>}
      </DialogHeader>
      <OrgMemberPicker orgID={orgID} tenant={tenant} />
      <DialogFooter>
        <Button variant="outline" onClick={onDone}>
          {skipLabel}
        </Button>
      </DialogFooter>
    </DialogContent>
  );
}

