import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useTenantUsers, useSetUserRole } from "@/lib/queries/users";
import { useEntitlements } from "@/lib/queries/org";
import { useRoles } from "@/lib/queries/roles";
import { ROLES, ROLE_LABELS } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";

export function RBAC() {
  const { me } = useAuth();
  const canWrite = me.permissions.includes("users:write");
  const users = useTenantUsers(me.tenant.id);
  const setRole = useSetUserRole(me.tenant.id);
  const entitlements = useEntitlements(me.organization.id);
  const licensedForCustomRoles = !!entitlements.data?.custom_roles;
  // Only fetched once entitlements confirm the route exists at all (see
  // useRoles' doc) — its result also seeds a custom role into the
  // per-user Select below, so a role this tenant just created is
  // immediately assignable, not just listed.
  const roles = useRoles(me.tenant.id, licensedForCustomRoles);
  const customRoleNames = (roles.data ?? [])
    .filter((r) => !r.is_system)
    .map((r) => r.name)
    .sort((a, b) => a.localeCompare(b));

  return (
    <div>
      <PageHeader
        level="panel"
        title="RBAC — tenant roles"
        subtitle="Assign what each user in this tenant can do."
      />

      <div className="grid gap-6 lg:grid-cols-[1fr_300px]">
        <div>
          {users.isLoading && <Skeleton className="h-40 w-full" />}
          {users.data && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>User</TableHead>
                  <TableHead>Role</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {users.data.map((u) => (
                  <TableRow key={u.id}>
                    <TableCell>{u.email}</TableCell>
                    <TableCell>
                      {canWrite ? (
                        <Select
                          value={u.role || undefined}
                          onValueChange={(v) =>
                            setRole.mutate(
                              { userID: u.id, role: v },
                              {
                                onSuccess: () =>
                                  toast.success(`${u.email} is now ${v}`),
                                onError: (err) =>
                                  toast.error(
                                    `Couldn't set role: ${(err as Error).message}`,
                                  ),
                              },
                            )
                          }
                        >
                          <SelectTrigger
                            aria-label={`Role for ${u.email}`}
                            className="max-w-56"
                          >
                            <SelectValue placeholder="No role — pick one" />
                          </SelectTrigger>
                          <SelectContent>
                            {ROLES.map((r) => (
                              <SelectItem key={r} value={r}>
                                {r}
                              </SelectItem>
                            ))}
                            {customRoleNames.map((name) => (
                              <SelectItem key={name} value={name}>
                                {name} (custom)
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      ) : u.role ? (
                        <Badge>{u.role}</Badge>
                      ) : (
                        <span className="text-text-muted">No role</span>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </div>

        <div className="space-y-3">
          <h2 className="text-xs font-semibold uppercase tracking-wide text-text-muted">
            Role scope
          </h2>
          {ROLES.map((r) => (
            <Card key={r}>
              <CardTitle>{r}</CardTitle>
              <CardDescription>
                {ROLE_LABELS[r].replace(/^[^—]+— /, "")}
              </CardDescription>
            </Card>
          ))}
        </div>
      </div>

      <div className="mt-6">
        <EnterprisePanel
          title="Custom roles"
          description="Build this tenant's own bundle of fine-grained permissions when the five system roles above don't fit."
          unlocked={entitlements.data?.custom_roles}
          loading={entitlements.isLoading}
          upsell="Upgrade to create, edit, and delete this tenant's own roles from the full permission catalog."
        >
          <CustomRolesSummary
            loading={roles.isLoading}
            customCount={customRoleNames.length}
          />
        </EnterprisePanel>
      </div>
    </div>
  );
}

// Reached from here via the drill-in "Manage roles" link, same pattern
// as Upstreams → Add Upstream — the full CRUD list/form live at
// /rbac/roles, not inline on this screen (34 permission checkboxes don't
// fit a summary card). Takes the already-fetched roles data as props
// rather than querying again — RBAC() above needs the same data anyway,
// to seed the per-user Select with this tenant's custom role names.
function CustomRolesSummary({
  loading,
  customCount,
}: {
  loading: boolean;
  customCount: number;
}) {
  return (
    <div className="flex items-center justify-between gap-4">
      {loading ? (
        <Skeleton className="h-5 w-40" />
      ) : (
        <p className="text-sm text-text-muted">
          <b className="text-text">{customCount}</b> custom role
          {customCount === 1 ? "" : "s"} defined for this tenant.
        </p>
      )}
      <Button asChild size="sm">
        <Link to="/access/rbac/roles">Manage custom roles</Link>
      </Button>
    </div>
  );
}
