import { toast } from "sonner";
import { useAuth } from "@/lib/auth";
import { useTenantUsers, useSetUserRole } from "@/lib/queries/users";
import { useEntitlements } from "@/lib/queries/org";
import { useRoles } from "@/lib/queries/roles";
import { ROLES, ROLE_LABELS } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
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
        title="Member Permissions"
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
                            <SelectValue placeholder="No role, pick one" />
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
                {ROLE_LABELS[r].replace(/^[^:]+:\s*/, "")}
              </CardDescription>
            </Card>
          ))}
        </div>
      </div>
    </div>
  );
}
