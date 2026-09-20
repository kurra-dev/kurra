import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useInfiniteTenantUsers,
  useCreateTenantUser,
  useRevokeUserSessions,
  useRemoveTenantUser,
} from "@/lib/queries/users";
import { APIError } from "@/lib/api";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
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
export function Users() {
  const { me } = useAuth();
  const users = useInfiniteTenantUsers(me.tenant.id);
  const revokeSessions = useRevokeUserSessions(me.tenant.id);
  const removeUser = useRemoveTenantUser(me.tenant.id);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  // users:write gates add/remove (matches createTenantUserHandler's/
  // removeTenantUserHandler's own RequireAdminPermission check exactly);
  // sessions:revoke gates Sign out separately — a caller can plausibly
  // have one permission without the other, so each write affordance
  // disappears outright (not disabled) on its own real permission,
  // same posture as tokens.tsx's canWrite.
  const canWrite = me.permissions.includes("users:write");
  const canRevokeSessions = me.permissions.includes("sessions:revoke");

  const results = users.data?.pages.flatMap((page) => page.data) ?? [];
  // You can't remove or bulk-select your own account (the server 403s
  // the single-remove case — see removeTenantUserHandler) — your own
  // row is simply unselectable, same as the wireframe's own
  // "Sarah (you)... unselectable" rule.
  const selectableIDs = results.filter((u) => u.id !== me.user_id).map((u) => u.id);
  const allSelected = selectableIDs.length > 0 && selectableIDs.every((id) => selected.has(id));

  function toggleAll() {
    setSelected(allSelected ? new Set() : new Set(selectableIDs));
  }
  function toggleOne(id: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function removeMany(ids: string[]) {
    let failures = 0;
    Promise.allSettled(ids.map((id) => removeUser.mutateAsync(id))).then((outcomes) => {
      failures = outcomes.filter((o) => o.status === "rejected").length;
      if (failures === 0) {
        toast.success(`Removed ${ids.length} ${ids.length === 1 ? "user" : "users"}`);
      } else {
        toast.error(`Removed ${ids.length - failures} of ${ids.length} — ${failures} failed`);
      }
      setSelected(new Set());
    });
  }

  return (
    <div>
      <PageHeader
        level="panel"
        title="Users"
        subtitle={`Who has access to the ${me.tenant.name} tenant.`}
        action={
          canWrite && (
            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
              <DialogTrigger asChild>
                <Button>+ Add user</Button>
              </DialogTrigger>
              <AddUserDialog
                tenantID={me.tenant.id}
                onDone={() => setDialogOpen(false)}
              />
            </Dialog>
          )
        }
      />

      {users.isLoading && <Skeleton className="h-40 w-full" />}

      {!users.isLoading && results.length === 0 && (
        <EmptyState
          title="No users added yet"
          description="Add someone by email, then give them a role from RBAC — signing in via GitHub also provisions a user automatically."
        />
      )}

      {!users.isLoading && results.length > 0 && (
        <>
          {canWrite && selected.size > 0 && (
            <div className="mb-3 flex items-center justify-between rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3.5 py-2.5">
              <span className="text-sm font-medium text-text">
                {selected.size} selected
              </span>
              <div className="flex items-center gap-2">
                <ConfirmDeleteDialog
                  trigger={
                    <Button variant="destructive" size="sm">
                      Remove
                    </Button>
                  }
                  title="Remove users"
                  description={`This permanently deletes ${selected.size} ${selected.size === 1 ? "account" : "accounts"} from ${me.tenant.name} — this can't be undone.`}
                  confirmLabel="Remove"
                  pending={removeUser.isPending}
                  onConfirm={() => removeMany([...selected])}
                />
                <Button variant="ghost" size="sm" onClick={() => setSelected(new Set())}>
                  Cancel
                </Button>
              </div>
            </div>
          )}

          <Table>
            <TableHeader>
              <TableRow>
                {canWrite && (
                  <TableHead className="w-8">
                    <input
                      type="checkbox"
                      className="h-4 w-4 accent-accent"
                      aria-label="Select all users"
                      checked={allSelected}
                      disabled={selectableIDs.length === 0}
                      onChange={toggleAll}
                    />
                  </TableHead>
                )}
                <TableHead>User</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {results.map((u) => {
                const isSelf = u.id === me.user_id;
                return (
                  <TableRow key={u.id}>
                    {canWrite && (
                      <TableCell>
                        <input
                          type="checkbox"
                          className="h-4 w-4 accent-accent"
                          aria-label={`Select ${u.email}`}
                          checked={selected.has(u.id)}
                          disabled={isSelf}
                          onChange={() => toggleOne(u.id)}
                        />
                      </TableCell>
                    )}
                    <TableCell>
                      {u.email}
                      {isSelf && <span className="ml-1.5 text-xs text-text-muted">(you)</span>}
                    </TableCell>
                    <TableCell>
                      {u.role ? (
                        <Badge>{u.role}</Badge>
                      ) : (
                        <Link
                          to="/access/rbac"
                          className="text-sm text-text-muted underline hover:text-text"
                        >
                          No role — assign in RBAC
                        </Link>
                      )}
                    </TableCell>
                    <TableCell className="text-right">
                      <div className="flex items-center justify-end gap-2">
                        {canRevokeSessions && (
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
                        )}
                        {canWrite && !isSelf && (
                          <ConfirmDeleteDialog
                            trigger={
                              <Button
                                variant="destructive"
                                size="sm"
                                aria-label={`Remove ${u.email}`}
                              >
                                Remove
                              </Button>
                            }
                            title="Remove user"
                            description={`This permanently deletes ${u.email}'s account in ${me.tenant.name} — this can't be undone.`}
                            confirmLabel="Remove"
                            pending={removeUser.isPending}
                            onConfirm={() =>
                              removeUser.mutate(u.id, {
                                onSuccess: () => toast.success(`Removed ${u.email}`),
                                onError: (err) =>
                                  toast.error(
                                    `Couldn't remove user: ${(err as Error).message}`,
                                  ),
                              })
                            }
                          />
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>

          {users.hasNextPage && (
            <div className="mt-4 flex justify-center">
              <Button
                variant="outline"
                size="sm"
                onClick={() => users.fetchNextPage()}
                disabled={users.isFetchingNextPage}
              >
                {users.isFetchingNextPage ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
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
