import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useTenantUsers,
  useCreateTenantUser,
  useRevokeUserSessions,
} from "@/lib/queries/users";
import { APIError } from "@/lib/api";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { Pagination, paginate } from "@/components/pagination";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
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

// "Add user" not "Invite" — there's no invitation-email system behind
// this yet, just POST .../users creating the row directly. See
// createTenantUserHandler's doc.
const PAGE_SIZE = 10;

export function Users() {
  const { me } = useAuth();
  const users = useTenantUsers(me.tenant.id);
  const revokeSessions = useRevokeUserSessions(me.tenant.id);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [page, setPage] = useState(0);
  const pageCount = users.data ? Math.ceil(users.data.length / PAGE_SIZE) : 0;
  const pageItems = users.data ? paginate(users.data, page, PAGE_SIZE) : [];

  return (
    <div>
      <PageHeader
        title="Users"
        subtitle={`Who has access to the ${me.tenant.name} tenant.`}
        action={
          <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
            <DialogTrigger asChild>
              <Button>+ Add user</Button>
            </DialogTrigger>
            <AddUserDialog
              tenantID={me.tenant.id}
              onDone={() => setDialogOpen(false)}
            />
          </Dialog>
        }
      />

      {users.isLoading && <Skeleton className="h-40 w-full" />}

      {users.data && users.data.length === 0 && (
        <EmptyState
          title="No users added yet"
          description="Add someone by email, then give them a role from RBAC — signing in via GitHub also provisions a user automatically."
        />
      )}

      {users.data && users.data.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>User</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pageItems.map((u) => (
                <TableRow key={u.id}>
                  <TableCell>{u.email}</TableCell>
                  <TableCell>
                    {u.role ? (
                      <Badge>{u.role}</Badge>
                    ) : (
                      <Link
                        to="/rbac"
                        className="text-sm text-text-muted underline hover:text-text"
                      >
                        No role — assign in RBAC
                      </Link>
                    )}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      variant="outline"
                      size="sm"
                      aria-label={`Sign ${u.email} out everywhere`}
                      disabled={revokeSessions.isPending}
                      onClick={() =>
                        revokeSessions.mutate(u.id, {
                          onSuccess: () =>
                            toast.success(`Signed ${u.email} out everywhere`),
                          onError: (err) =>
                            toast.error(
                              `Couldn't revoke sessions: ${(err as Error).message}`,
                            ),
                        })
                      }
                    >
                      Sign out everywhere
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <Pagination
            page={page}
            pageCount={pageCount}
            onPageChange={setPage}
          />
        </>
      )}
    </div>
  );
}

function AddUserDialog({
  tenantID,
  onDone,
}: {
  tenantID: string;
  onDone: () => void;
}) {
  const createUser = useCreateTenantUser(tenantID);
  const [email, setEmail] = useState("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!email) {
      setError("Email is required.");
      return;
    }
    createUser.mutate(email, {
      onSuccess: () => {
        toast.success(`Added ${email}`);
        onDone();
      },
      onError: (err) =>
        setError(err instanceof APIError ? err.message : "Couldn't add user."),
    });
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Add user</DialogTitle>
        <DialogDescription>
          Creates the user record — pair with RBAC to give them a role.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="user-email">
            Email <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="user-email"
            type="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            placeholder="person@example.com"
          />
        </div>
        <DialogFooter>
          <Button type="submit" disabled={createUser.isPending}>
            {createUser.isPending ? "Adding…" : "Add user"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}
