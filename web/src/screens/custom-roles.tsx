import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useEntitlements } from "@/lib/queries/org";
import { useRoles, useDeleteRole } from "@/lib/queries/roles";
import { ROLES, type Role, type RoleRecord } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// Every system role plus this tenant's own custom roles — matches
// CustomRoles.dc.html. System roles are read-only here (Edit/Delete
// always 409, per rbac.ErrImmutable — decision 12), so they render with
// no actions rather than disabled buttons that only fail on click.
export function CustomRoles() {
  const { me } = useAuth();
  const canWrite = me.permissions.includes("roles:write");
  const entitlements = useEntitlements(me.organization.id);
  const licensed = !!entitlements.data?.custom_roles;
  const roles = useRoles(me.tenant.id, licensed);
  const deleteRole = useDeleteRole(me.tenant.id);

  const systemRoles = [...(roles.data ?? [])]
    .filter((r) => r.is_system)
    .sort(
      (a, b) => ROLES.indexOf(a.name as Role) - ROLES.indexOf(b.name as Role),
    );
  const customRoles = [...(roles.data ?? [])]
    .filter((r) => !r.is_system)
    .sort((a, b) => a.name.localeCompare(b.name));

  return (
    <div>
      <PageHeader
        level="panel"
        title="System roles"
        subtitle="Default system roles shipped with Kurra"
      />

      <EnterprisePanel
        title="Default system roles"
        description="System roles are read-only here; only your own can be edited or deleted."
        unlocked={licensed}
        loading={entitlements.isLoading}
        upsell="Upgrade to create, edit, and delete this tenant's own roles from the full permission catalog. The five system roles stay available on every tier."
        preview={
          <div className="flex items-center justify-between">
            <div>
              <div className="text-sm font-semibold">Release Manager</div>
              <code className="font-mono text-[11px] text-text-muted">
                artifacts:read, oci_images:read, governance:write
              </code>
            </div>
            <div className="flex gap-3 text-sm">
              <span>Edit</span>
              <span>Delete</span>
            </div>
          </div>
        }
      >
        {roles.isLoading && <Skeleton className="h-40 w-full" />}

        {roles.data && (
          <>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Permissions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {[...systemRoles].map((role) => (
                  <TableRow key={role.id}>
                    <TableCell>
                      <span className="font-semibold">{role.name}</span>
                      {role.is_system && (
                        <Badge variant="outline" className="ml-2">
                          System
                        </Badge>
                      )}
                      {role.description && (
                        <div className="mt-0.5 text-xs text-text-muted">
                          {role.description}
                        </div>
                      )}
                    </TableCell>
                    <TableCell>
                      <PermissionSummary role={role} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </>
        )}
      </EnterprisePanel>


      <br />










      <PageHeader
        level="panel"
        title="Custom roles"
        subtitle="Every system role plus this tenant's own: build one when the fixed five don't fit."
        action={
          licensed &&
          canWrite && (
            <Button asChild>
              <Link to="/access/rbac/roles/new">+ Create Role</Link>
            </Button>
          )
        }
      />

      <EnterprisePanel
        title="Tenant roles"
        description="System roles are read-only here; only your own can be edited or deleted."
        unlocked={licensed}
        loading={entitlements.isLoading}
        upsell="Upgrade to create, edit, and delete this tenant's own roles from the full permission catalog. The five system roles stay available on every tier."
        preview={
          <div className="flex items-center justify-between">
            <div>
              <div className="text-sm font-semibold">Release Manager</div>
              <code className="font-mono text-[11px] text-text-muted">
                artifacts:read, oci_images:read, governance:write
              </code>
            </div>
            <div className="flex gap-3 text-sm">
              <span>Edit</span>
              <span>Delete</span>
            </div>
          </div>
        }
      >
        {roles.isLoading && <Skeleton className="h-40 w-full" />}

        {roles.data && (
          <>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Name</TableHead>
                  <TableHead>Permissions</TableHead>
                  <TableHead>
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {[...customRoles].map((role) => (
                  <TableRow key={role.id}>
                    <TableCell>
                      <span className="font-semibold">{role.name}</span>
                      {role.is_system && (
                        <Badge variant="outline" className="ml-2">
                          System
                        </Badge>
                      )}
                      {role.description && (
                        <div className="mt-0.5 text-xs text-text-muted">
                          {role.description}
                        </div>
                      )}
                    </TableCell>
                    <TableCell>
                      <PermissionSummary role={role} />
                    </TableCell>
                    <TableCell className="text-right">
                      {role.is_system || !canWrite ? (
                        <span className="text-text-muted">–</span>
                      ) : (
                        <div className="flex justify-end gap-3">
                          <Button variant="ghost" size="sm" asChild>
                            <Link
                              to="/access/rbac/roles/$roleId"
                              params={{ roleId: role.id }}
                              aria-label={`Edit ${role.name}`}
                            >
                              Edit
                            </Link>
                          </Button>
                          <ConfirmDeleteDialog
                            trigger={
                              <Button
                                variant="destructive"
                                size="sm"
                                aria-label={`Delete ${role.name}`}
                              >
                                Delete
                              </Button>
                            }
                            title="Delete custom role"
                            description={`This permanently removes "${role.name}". Anyone still assigned it keeps their access until you reassign them; deletion is blocked while it's still in use.`}
                            confirmLabel="Delete"
                            pending={deleteRole.isPending}
                            onConfirm={() =>
                              deleteRole.mutate(role.id, {
                                onSuccess: () =>
                                  toast.success(`Deleted ${role.name}`),
                                onError: (err) =>
                                  toast.error(
                                    `Couldn't delete ${role.name}: ${(err as Error).message}`,
                                  ),
                              })
                            }
                          />
                        </div>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            {customRoles.length === 0 && (
              <p className="mt-4 text-center text-sm text-text-muted">
                No custom roles yet. Create one to get started.
              </p>
            )}
            <p className="mt-4 text-xs text-text-muted">
              Deleting a role still assigned to a user or token is blocked.
              Reassign everyone off it first.
            </p>
          </>
        )}
      </EnterprisePanel>
    </div>
  );
}

function PermissionSummary({ role }: { role: RoleRecord }) {
  if (role.permissions.length === 0) {
    return <span className="text-xs text-text-muted">No permissions</span>;
  }
  const shown = role.permissions.slice(0, 3);
  const remaining = role.permissions.length - shown.length;
  return (
    <div className="flex flex-wrap items-center gap-1">
      {shown.map((p) => (
        <code
          key={p}
          className="rounded-full border border-border bg-surface-alt px-2 py-0.5 font-mono text-[11px] text-text-muted"
        >
          {p}
        </code>
      ))}
      {remaining > 0 && (
        <span className="text-[11px] text-text-muted">+{remaining} more</span>
      )}
    </div>
  );
}
