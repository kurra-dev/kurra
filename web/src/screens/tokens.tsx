import { useState } from "react";
import { Copy } from "lucide-react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useTokens,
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
import { Pagination, paginate } from "@/components/pagination";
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

const PAGE_SIZE = 10;

export function Tokens() {
  const { me } = useAuth();
  const tokens = useTokens(me.tenant.id);
  const revokeToken = useRevokeToken(me.tenant.id);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [minted, setMinted] = useState<Token | null>(null);
  const [page, setPage] = useState(0);
  const pageCount = tokens.data ? Math.ceil(tokens.data.length / PAGE_SIZE) : 0;
  const pageItems = tokens.data ? paginate(tokens.data, page, PAGE_SIZE) : [];

  return (
    <div>
      <PageHeader
        title="Tokens"
        subtitle="Long-lived credentials for CLI / CI / package-manager use."
        action={
          <Dialog
            open={dialogOpen}
            onOpenChange={(open) => {
              setDialogOpen(open);
              if (!open) setMinted(null);
            }}
          >
            <DialogTrigger asChild>
              <Button>+ Create token</Button>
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
        }
      />

      {tokens.isLoading && <Skeleton className="h-40 w-full" />}

      {tokens.data && tokens.data.length === 0 && (
        <EmptyState
          title="No tokens issued yet"
          description="A token is what a CLI, CI job, or package manager authenticates with — create one to start pulling through this tenant's cache."
        />
      )}

      {tokens.data && tokens.data.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>Created</TableHead>
                <TableHead>Last used</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pageItems.map((tok) => (
                <TableRow key={tok.id}>
                  <TableCell>{tok.name}</TableCell>
                  <TableCell>
                    <Badge>{tok.role}</Badge>
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <LocalDate iso={tok.created_at} />
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {tok.last_used_at ? <LocalDate iso={tok.last_used_at} /> : "Never"}
                  </TableCell>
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
                      description={`This immediately invalidates "${tok.name}" — anything still using it starts failing on its next request.`}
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
        <DialogDescription>
          Name: <b className="text-text">{token.name}</b>
        </DialogDescription>
      </DialogHeader>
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
