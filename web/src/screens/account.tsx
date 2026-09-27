import { useState } from "react";
import { Copy } from "lucide-react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useMyTokens,
  useCreateMyToken,
  useRevokeMyToken,
  useMySessions,
  useRevokeMySession,
  useRevokeMyOtherSessions,
} from "@/lib/queries/account";
import { APIError } from "@/lib/api";
import { describeUserAgent } from "@/lib/user-agent";
import type { Token } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { LocalDateTime } from "@/components/local-time";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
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

// Matches Account.dc.html — reached only from the avatar (app-shell.tsx),
// never the sidebar: it's the caller's own identity/tokens/sessions,
// available at every role with no permission gate at all (see
// internal/api/me_self_service.go's doc — deliberately un-tenant-scoped
// in the URL and not admin-gated, since every authenticated principal
// needs to manage their own credentials regardless of what else they
// can do).
export function Account() {
  const { me } = useAuth();
  const initials = (me.name || me.login || me.tenant.name)
    .slice(0, 2)
    .toUpperCase();

  return (
    <div>
      <PageHeader
        title="Your Account"
        subtitle="Manage your access tokens and authenticated sessions below."
      />
      <Card className="mb-6">
        <div className="flex items-center gap-4">
          <Avatar className="h-12 w-12 text-base">
            {me.avatar_url && <AvatarImage src={me.avatar_url} alt="" />}
            <AvatarFallback>{initials}</AvatarFallback>
          </Avatar>
          <div>
            <div className="flex items-center gap-2 text-sm font-semibold">
              {me.name || me.login || "You"}
              <Badge variant="outline">{me.role}</Badge>
            </div>
            <div className="text-xs text-text-muted">
              id: {me.user_id}
            </div>
          </div>
        </div>
      </Card>

      <div className="space-y-6">
        <MyTokensCard />
        <MySessionsCard />
      </div>
    </div>
  );
}

function MyTokensCard() {
  const { me } = useAuth();
  const tokens = useMyTokens();
  const revokeToken = useRevokeMyToken();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [minted, setMinted] = useState<Token | null>(null);

  return (
    <Card>
      <div className="mb-4 flex items-start justify-between gap-4">
        <div>
          <CardTitle>Your Tokens</CardTitle>
          <CardDescription>
            Personal API tokens scoped to your identity. Lists every token
            across the {me.organization.name} organization where your
            account has access.
          </CardDescription>
        </div>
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
            <MintedMyTokenDialog
              token={minted}
              onDone={() => setDialogOpen(false)}
            />
          ) : (
            <CreateMyTokenDialog onMinted={setMinted} />
          )}
        </Dialog>
      </div>

      {tokens.isLoading && <Skeleton className="h-24 w-full" />}

      {tokens.data && tokens.data.length === 0 && (
        <p className="py-4 text-center text-sm text-text-muted">
          No personal tokens yet. Create one to authenticate a CLI or
          script as yourself.
        </p>
      )}

      {tokens.data && tokens.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Tenant</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>Created</TableHead>
              <TableHead>Last used</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {tokens.data.map((tok) => (
              <TableRow key={tok.id}>
                <TableCell className="font-semibold">{tok.name}</TableCell>
                <TableCell className="text-text-muted">
                  {tok.tenant_name}
                </TableCell>
                <TableCell>
                  <Badge>{tok.role}</Badge>
                </TableCell>
                <TableCell className="text-text-muted">
                  <LocalDateTime iso={tok.created_at} />
                </TableCell>
                <TableCell className="text-text-muted">
                  {tok.last_used_at ? (
                    <LocalDateTime iso={tok.last_used_at} />
                  ) : (
                    "Never"
                  )}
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
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Card>
  );
}

function CreateMyTokenDialog({
  onMinted,
}: {
  onMinted: (token: Token) => void;
}) {
  const createToken = useCreateMyToken();
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    createToken.mutate(name.trim(), {
      onSuccess: (token) => onMinted(token),
      onError: (err) =>
        setError(
          err instanceof APIError ? err.message : "Couldn't create token.",
        ),
    });
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Create Token</DialogTitle>
        <DialogDescription>
          The secret is shown exactly once, right after this. No role to
          pick: a personal token always gets your own current
          permissions, and changes if your role does.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="my-token-name">
            Name <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="my-token-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="My laptop"
          />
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

function MintedMyTokenDialog({
  token,
  onDone,
}: {
  token: Token;
  onDone: () => void;
}) {
  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Token Created</DialogTitle>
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
          <b>You won&apos;t see this secret again.</b> Copy it now and store
          it somewhere safe.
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

function MySessionsCard() {
  const sessions = useMySessions();
  const revokeSession = useRevokeMySession();
  const revokeOthers = useRevokeMyOtherSessions();

  const data = sessions.data ?? [];
  const hasOtherSessions = data.some((s) => !s.is_current);

  return (
    <Card>
      <div className="mb-4 flex items-start justify-between gap-4">
        <div>
          <CardTitle>Active Sessions</CardTitle>
          <CardDescription>
            Everywhere you&apos;re currently signed in. Logging out other
            sessions needs no elevated permission: it only ever affects
            your own identity.
          </CardDescription>
        </div>
        {hasOtherSessions && (
          <ConfirmDeleteDialog
            trigger={<Button variant="destructive">Log out other sessions</Button>}
            title="Log out other sessions"
            description="This immediately signs you out everywhere except this browser."
            confirmLabel="Log out other sessions"
            pending={revokeOthers.isPending}
            onConfirm={() =>
              revokeOthers.mutate(undefined, {
                onSuccess: () => toast.success("Logged out other sessions"),
                onError: (err) =>
                  toast.error(
                    `Couldn't log out other sessions: ${(err as Error).message}`,
                  ),
              })
            }
          />
        )}
      </div>

      {sessions.isLoading && <Skeleton className="h-24 w-full" />}

      {sessions.data && (
        <div className="divide-y divide-border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Device / User Agent</TableHead>
                <TableHead>IP Address</TableHead>
                <TableHead>Created</TableHead>
                <TableHead>Last Used</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.map((s) => (
                <TableRow key={s.id}>
                  <TableCell className="flex items-center gap-2 text-sm font-medium">
                    {describeUserAgent(s.user_agent)}
                    {s.is_current && (
                      <Badge className="bg-success-soft text-success">
                        This session
                      </Badge>
                    )}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {s.ip}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <LocalDateTime iso={s.created_at} />
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {s.is_current ? "Active now" : <>Last active <LocalDateTime iso={s.last_seen_at} /></>}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() =>
                        revokeSession.mutate(s.id, {
                          onSuccess: () => toast.success("Logged out"),
                          onError: (err) =>
                            toast.error(
                              `Couldn't log out: ${(err as Error).message}`,
                            ),
                        })
                      }
                      disabled={revokeSession.isPending || s.is_current}
                    >
                      Log out
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </Card>
  );
}
