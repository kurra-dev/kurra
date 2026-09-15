import { useState } from "react";
import { toast } from "sonner";

import { APIError } from "@/lib/api";
import {
  useOrgMemberships,
  useAddOrgMembership,
  useRemoveOrgMembership,
} from "@/lib/queries/org";
import type { OrgRole } from "@/lib/types";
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

export function OrgRBACPanel({ orgID }: { orgID: string }) {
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
              <TableRow key={m.user_id}>
                <TableCell className="font-mono text-xs">
                  {m.user_id}
                </TableCell>
                <TableCell className="capitalize">{m.role}</TableCell>
                <TableCell className="text-right">
                  <ConfirmDeleteDialog
                    trigger={
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={`Remove org role for ${m.user_id}`}
                      >
                        Remove
                      </Button>
                    }
                    title="Remove org-level role"
                    description={`This removes ${m.user_id}'s org-wide ${m.role} role. Their tenant-level roles are untouched.`}
                    confirmLabel="Remove"
                    pending={removeMembership.isPending}
                    onConfirm={() =>
                      removeMembership.mutate(m.user_id, {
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
  const [role, setRole] = useState<OrgRole>("viewer");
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
              <SelectItem value="viewer">
                Viewer — same as an ordinary tenant admin, read-only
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
