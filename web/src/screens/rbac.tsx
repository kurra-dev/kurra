import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useTenantUsers, useSetUserRole } from "@/lib/queries/users";
import { ROLES, ROLE_LABELS, type Role } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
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
  const users = useTenantUsers(me.tenant.id);
  const setRole = useSetUserRole(me.tenant.id);

  return (
    <div>
      <PageHeader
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
                      <Select
                        value={u.role || undefined}
                        onValueChange={(v) =>
                          setRole.mutate(
                            { userID: u.id, role: v as Role },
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
                        </SelectContent>
                      </Select>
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
    </div>
  );
}
