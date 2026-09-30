import { useState } from "react";
import { Copy } from "lucide-react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useInfiniteTokens,
  useCreateToken,
  useRevokeToken,
} from "@/lib/queries/tokens";
import { useTenantUsers } from "@/lib/queries/users";
import { useEntitlements } from "@/lib/queries/org";
import { useRoles } from "@/lib/queries/roles";
import { APIError } from "@/lib/api";
import { ROLES, ROLE_LABELS, type Token } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { LocalDate } from "@/components/local-time";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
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

export function Tokens() {
  const { me } = useAuth();
  const tokens = useInfiniteTokens(me.tenant.id);
  const revokeToken = useRevokeToken(me.tenant.id);
  const users = useTenantUsers(me.tenant.id);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [minted, setMinted] = useState<Token | null>(null);

  // Gate write affordances by the real resolved permission (matches the
  // server's own RequireAdminPermission(rbac.PermissionTokensWrite)
  // check exactly, including for a tenant's own custom role) — omit the
  // "+ Create token" button and every Revoke action outright rather than
  // rendering them disabled, per the audit's nav-permission finding.
  const canWrite = me.permissions.includes("tokens:write");

  const results = tokens.data?.pages.flatMap((page) => page.data) ?? [];
  const usersByID = new Map((users.data ?? []).map((u) => [u.id, u.email]));

  // No real name exists anywhere for another tenant member (tenancy.User
  // only ever carries an email — see Token.CreatedBy's doc) — the
  // signed-in caller's own OAuth-profile name/login is the one exception
  // (Me.name/Me.login), so a token attributed to *you* gets that; every
  // other attribution falls back to email, and an unattributed token
  // (the bootstrap admin token) shows an em dash.
  function createdByLabel(userID: string | undefined): string {
    if (!userID) return "–";
    if (userID === me.user_id) return me.name || me.login || "You";
    return usersByID.get(userID) ?? "Unknown user";
  }

  return (
    <div>
      <PageHeader
        level="panel"
        title="Tokens"
        subtitle="Long-lived credentials for CLI / CI / package-manager use."
        action={
          canWrite && (
            <Dialog
              open={dialogOpen}
              onOpenChange={(open) => {
                setDialogOpen(open);
                if (!open) setMinted(null);
              }}
            >
              <DialogTrigger asChild>
                <Button>+ Create Token</Button>
              </DialogTrigger>
              {minted ? (
                <MintedTokenDialog
                  token={minted}
                  onDone={() => setDialogOpen(false)}
                />
              ) : (
                <CreateTokenDialog tenantID={me.tenant.id} onMinted={setMinted} />
              )}
            </Dialog>
          )
        }
      />

      {tokens.isLoading && <Skeleton className="h-40 w-full" />}

      {!tokens.isLoading && results.length === 0 && (
        <EmptyState
          title="No tokens issued yet"
          description="A token is what a CLI, CI job, or package manager authenticates with. Create one to start pulling through this tenant's cache."
        />
      )}

      {!tokens.isLoading && results.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>Created by</TableHead>
                <TableHead>Created</TableHead>
                <TableHead>Last used</TableHead>
                <TableHead>Expires</TableHead>
                {canWrite && (
                  <TableHead>
                    <span className="sr-only">Actions</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {results.map((tok) => (
                <TableRow key={tok.id}>
                  <TableCell>{tok.name}</TableCell>
                  <TableCell>
                    <Badge>{tok.role}</Badge>
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {createdByLabel(tok.created_by)}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <LocalDate iso={tok.created_at} />
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {tok.last_used_at ? <LocalDate iso={tok.last_used_at} /> : "Never"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {tok.expires_at ? <LocalDate iso={tok.expires_at} /> : "Never"}
                  </TableCell>
                  {canWrite && (
                    <TableCell className="text-right">
                      <ConfirmDeleteDialog
                        trigger={
                          <Button
                            variant="destructive"
                            size="sm"
                            aria-label={`Revoke ${tok.name}`}
                          >
                            Revoke
                          </Button>
                        }
                        title="Revoke token"
                        description={`This immediately invalidates "${tok.name}". Anything still using it starts failing on its next request.`}
                        confirmLabel="Revoke"
                        pending={revokeToken.isPending}
                        onConfirm={() =>
                          revokeToken.mutate(tok.id, {
                            onSuccess: () => toast.success(`Revoked ${tok.name}`),
                            onError: (err) =>
                              toast.error(
                                `Couldn't revoke token: ${(err as Error).message}`,
                              ),
                          })
                        }
                      />
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>

          {tokens.hasNextPage && (
            <div className="mt-4 flex justify-center">
              <Button
                variant="outline"
                size="sm"
                onClick={() => tokens.fetchNextPage()}
                disabled={tokens.isFetchingNextPage}
              >
                {tokens.isFetchingNextPage ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function CreateTokenDialog({
  tenantID,
  onMinted,
}: {
  tenantID: string;
  onMinted: (token: Token) => void;
}) {
  const { me } = useAuth();
  const createToken = useCreateToken(tenantID);
  const users = useTenantUsers(tenantID);
  const entitlements = useEntitlements(me.organization.id);
  // Same "don't fetch until entitlements say unlocked" posture as
  // rbac.tsx — see useRoles' doc.
  const roles = useRoles(tenantID, !!entitlements.data?.custom_roles);
  const customRoleNames = (roles.data ?? [])
    .filter((r) => !r.is_system)
    .map((r) => r.name)
    .sort((a, b) => a.localeCompare(b));
  const [name, setName] = useState("");
  const [role, setRole] = useState<string>("member");
  const [userID, setUserID] = useState<string>("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name) {
      setError("Name is required.");
      return;
    }
    createToken.mutate(
      { name, role, user_id: userID || undefined },
      {
        onSuccess: (token) => onMinted(token),
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't create token.",
          ),
      },
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Create token</DialogTitle>
        <DialogDescription>
          The secret is shown exactly once, right after this.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="token-name">
            Name <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="token-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="ci-pipeline"
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="token-role">Role</Label>
          <Select value={role} onValueChange={setRole}>
            <SelectTrigger id="token-role">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {ROLES.map((r) => (
                <SelectItem key={r} value={r}>
                  {ROLE_LABELS[r]}
                </SelectItem>
              ))}
              {customRoleNames.map((roleName) => (
                <SelectItem key={roleName} value={roleName}>
                  {roleName} (custom)
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="token-user">
            Attribute to{" "}
            <span className="font-normal italic text-text-muted">Optional</span>
          </Label>
          <Select value={userID} onValueChange={setUserID}>
            <SelectTrigger id="token-user">
              <SelectValue placeholder="You (the calling admin)" />
            </SelectTrigger>
            <SelectContent>
              {(users.data ?? []).map((u) => (
                <SelectItem key={u.id} value={u.id}>
                  {u.email}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <DialogFooter>
          <Button type="submit" disabled={createToken.isPending}>
            {createToken.isPending ? "Creating…" : "Create token"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}

function MintedTokenDialog({
  token,
  onDone,
}: {
  token: Token;
  onDone: () => void;
}) {
  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Token created</DialogTitle>
      </DialogHeader>
      <div className="space-y-1 text-sm">
        <div className="flex items-center justify-between">
          <span className="text-text-muted">Name</span>
          <span className="font-medium text-text">{token.name}</span>
        </div>
        <div className="flex items-center justify-between">
          <span className="text-text-muted">Role</span>
          <span className="font-medium text-text">{token.role}</span>
        </div>
      </div>
      <Alert>
        <AlertDescription>
          <b>You won&apos;t see this secret again.</b> Copy it now and store it
          somewhere safe.
        </AlertDescription>
      </Alert>
      <div className="mt-4 flex items-center justify-between gap-2 rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3 py-2.5">
        <code className="overflow-x-auto whitespace-nowrap font-mono text-sm">
          {token.plaintext}
        </code>
        <Button
          type="button"
          size="icon"
          variant="outline"
          aria-label="Copy"
          title="Copy"
          onClick={() => {
            navigator.clipboard?.writeText(token.plaintext ?? "");
            toast.success("Copied to clipboard");
          }}
        >
          <Copy />
        </Button>
      </div>
      <DialogFooter>
        <Button onClick={onDone}>Done</Button>
      </DialogFooter>
    </DialogContent>
  );
}
