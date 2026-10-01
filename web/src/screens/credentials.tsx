import { useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useCredentials,
  useCreateCredential,
  useDeleteCredential,
} from "@/lib/queries/credentials";
import { useUpstreams } from "@/lib/queries/upstreams";
import { useAptUpstreams } from "@/lib/queries/apt-upstreams";
import { useSlugUpstreams } from "@/lib/queries/slug-upstreams";
import { APIError } from "@/lib/api";
import {
  CREDENTIALED_ECOSYSTEMS,
  DEFAULT_UPSTREAM_HOSTS,
  type CredentialedEcosystem,
  type CredentialScheme,
} from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { EcosystemBadge } from "@/components/ecosystem-icon";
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

// Ecosystems whose credential attaches to one specific tenant-configured
// upstream (see isMultiUpstreamEcosystem's doc) rather than that
// ecosystem's single fixed default — docker/helm (queries/upstreams.ts)
// and apt/composer/rpm (queries/apt-upstreams.ts, slug-upstreams.ts —
// separate stores/tables entirely).
const MULTI_UPSTREAM_ECOSYSTEMS = new Set<CredentialedEcosystem>([
  "docker",
  "helm",
  "apt",
  "composer",
  "rpm",
]);

export function Credentials() {
  const { me } = useAuth();
  const credentials = useCredentials(me.tenant.id);
  const upstreams = useUpstreams(me.tenant.id);
  const aptUpstreams = useAptUpstreams(me.tenant.id);
  const composerUpstreams = useSlugUpstreams("composer", me.tenant.id);
  const rpmUpstreams = useSlugUpstreams("rpm", me.tenant.id);
  const deleteCredential = useDeleteCredential(me.tenant.id);
  const [dialogOpen, setDialogOpen] = useState(false);

  // Keyed by id across both upstream stores — a docker/helm Upstream and
  // an apt AptUpstream are both real, independent uuid-primary-keyed
  // tables, so an id collision between them isn't a realistic concern.
  const upstreamByID = new Map<string, { hostname: string }>([
    ...(upstreams.data ?? []).map((u) => [u.id, u] as const),
    ...(aptUpstreams.data ?? []).map((u) => [u.id, { hostname: u.slug }] as const),
    ...(composerUpstreams.data ?? []).map((u) => [u.id, { hostname: u.slug }] as const),
    ...(rpmUpstreams.data ?? []).map((u) => [u.id, { hostname: u.slug }] as const),
  ]);

  return (
    <div>
      <PageHeader
        level="panel"
        title="Credentials"
        subtitle="Secrets used to authenticate to upstream registries. Values are never shown again after creation."
        action={
          <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
            <DialogTrigger asChild>
              <Button>+ Add credential</Button>
            </DialogTrigger>
            <AddCredentialDialog
              tenantID={me.tenant.id}
              onDone={() => setDialogOpen(false)}
            />
          </Dialog>
        }
      />

      {credentials.isLoading && <Skeleton className="h-40 w-full" />}

      {credentials.data && credentials.data.length === 0 && (
        <EmptyState
          title="No credentials configured yet"
          description="Every upstream fetch goes out anonymous until a credential is attached, needed for private or rate-limited registries."
        />
      )}

      {credentials.data && credentials.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Ecosystem</TableHead>
              <TableHead>Type</TableHead>
              <TableHead>Upstream</TableHead>
              <TableHead>Scheme</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {credentials.data.map((cred) => (
              <TableRow key={cred.id}>
                <TableCell>
                  <EcosystemBadge ecosystem={cred.ecosystem} />
                </TableCell>
                <TableCell>
                  <Badge variant="outline">
                    {cred.upstream_id ? "Mirror" : "Default"}
                  </Badge>
                </TableCell>
                <TableCell className="font-mono text-xs text-text-muted">
                  {cred.upstream_id
                    ? (upstreamByID.get(cred.upstream_id)?.hostname ??
                      cred.upstream_id)
                    : (DEFAULT_UPSTREAM_HOSTS[
                        cred.ecosystem as CredentialedEcosystem
                      ] ?? "–")}
                </TableCell>
                <TableCell>
                  {cred.scheme}
                  {cred.username ? `, ${cred.username}` : ""}
                </TableCell>
                <TableCell className="text-right">
                  <ConfirmDeleteDialog
                    trigger={
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={`Revoke ${cred.ecosystem} credential`}
                      >
                        Revoke
                      </Button>
                    }
                    title="Revoke credential"
                    description={`This permanently revokes the ${cred.ecosystem} credential. Any fetch that relied on it falls back to anonymous, or starts failing if the upstream requires auth.`}
                    confirmLabel="Revoke"
                    pending={deleteCredential.isPending}
                    onConfirm={() =>
                      deleteCredential.mutate(cred.id, {
                        onSuccess: () => toast.success("Credential revoked"),
                        onError: (err) =>
                          toast.error(
                            `Couldn't revoke credential: ${(err as Error).message}`,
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
    </div>
  );
}

function AddCredentialDialog({
  tenantID,
  onDone,
}: {
  tenantID: string;
  onDone: () => void;
}) {
  const createCredential = useCreateCredential(tenantID);
  const upstreams = useUpstreams(tenantID);
  const aptUpstreams = useAptUpstreams(tenantID);
  const composerUpstreams = useSlugUpstreams("composer", tenantID);
  const rpmUpstreams = useSlugUpstreams("rpm", tenantID);

  const [ecosystem, setEcosystem] = useState<CredentialedEcosystem>("npm");
  const [upstreamID, setUpstreamID] = useState("");
  const [scheme, setScheme] = useState<CredentialScheme>("bearer");
  const [username, setUsername] = useState("");
  const [secret, setSecret] = useState("");
  const [error, setError] = useState<string | null>(null);

  const needsUpstream = MULTI_UPSTREAM_ECOSYSTEMS.has(ecosystem);
  const slugUpstreams =
    ecosystem === "apt"
      ? aptUpstreams.data
      : ecosystem === "composer"
        ? composerUpstreams.data
        : ecosystem === "rpm"
          ? rpmUpstreams.data
          : undefined;
  const isSlugAddressed = ["apt", "composer", "rpm"].includes(ecosystem);
  // { id, label } either way — apt/composer/rpm upstreams have no
  // `hostname` field (slug-addressed, see AptUpstream's doc), so both
  // branches normalize to the same shape the Select below renders.
  const upstreamOptions = isSlugAddressed
    ? (slugUpstreams ?? []).map((u) => ({ id: u.id, label: u.slug }))
    : (upstreams.data ?? [])
        .filter((u) => u.ecosystem === ecosystem)
        .map((u) => ({ id: u.id, label: u.hostname }));

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!secret) {
      setError("Secret is required.");
      return;
    }
    if (needsUpstream && !upstreamID) {
      setError(`Pick which ${ecosystem} upstream this credential applies to.`);
      return;
    }
    createCredential.mutate(
      {
        ecosystem,
        upstream_id: needsUpstream ? upstreamID : undefined,
        scheme,
        username: scheme === "basic" ? username : undefined,
        secret,
      },
      {
        onSuccess: () => {
          toast.success("Credential added");
          onDone();
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't add credential.",
          ),
      },
    );
  }

  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Add credential</DialogTitle>
        <DialogDescription>Never shown again after creation.</DialogDescription>
      </DialogHeader>
      <form onSubmit={handleSubmit} className="space-y-4" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}

        <div className="space-y-1.5">
          <Label htmlFor="cred-eco">Ecosystem</Label>
          <Select
            value={ecosystem}
            onValueChange={(v) => {
              setEcosystem(v as CredentialedEcosystem);
              setUpstreamID("");
            }}
          >
            <SelectTrigger id="cred-eco">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {CREDENTIALED_ECOSYSTEMS.map((eco) => (
                <SelectItem key={eco} value={eco}>
                  {eco}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        {needsUpstream ? (
          <div className="space-y-1.5">
            <Label htmlFor="cred-upstream">
              Upstream{" "}
              <span className="font-normal text-text-muted">Required</span>
            </Label>
            <Select value={upstreamID} onValueChange={setUpstreamID}>
              <SelectTrigger id="cred-upstream">
                <SelectValue
                  placeholder={
                    upstreamOptions.length
                      ? "Select an upstream…"
                      : "No upstreams yet"
                  }
                />
              </SelectTrigger>
              <SelectContent>
                {upstreamOptions.map((u) => (
                  <SelectItem key={u.id} value={u.id}>
                    {u.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className="text-xs text-text-muted">
              {isSlugAddressed
                ? `${ecosystem} resolves the repository from the slug in the request path: pick which ${ecosystem} upstream (see Upstreams) this credential authenticates.${ecosystem === "composer" ? " Applies to metadata fetches only, not dist downloads." : ""}`
                : `${ecosystem} clients resolve the registry from the hostname in the image reference itself: pick which mirror hostname (see Upstreams) this credential authenticates.`}
            </p>
          </div>
        ) : (
          <p className="text-xs text-text-muted">
            Applies to {ecosystem}&apos;s default upstream (
            <span className="font-mono">
              {DEFAULT_UPSTREAM_HOSTS[ecosystem]}
            </span>
            ).
          </p>
        )}

        <div className="space-y-1.5">
          <Label htmlFor="cred-scheme">Scheme</Label>
          <Select
            value={scheme}
            onValueChange={(v) => setScheme(v as CredentialScheme)}
          >
            <SelectTrigger id="cred-scheme">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="bearer">Bearer token</SelectItem>
              <SelectItem value="basic">Basic auth</SelectItem>
              <SelectItem value="raw">
                Raw (unprefixed), Cargo's convention
              </SelectItem>
            </SelectContent>
          </Select>
        </div>

        {scheme === "basic" && (
          <div className="space-y-1.5">
            <Label htmlFor="cred-username">Username</Label>
            <Input
              id="cred-username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </div>
        )}

        <div className="space-y-1.5">
          <Label htmlFor="cred-secret">
            Secret <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="cred-secret"
            type="password"
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
            autoComplete="off"
          />
        </div>

        <DialogFooter>
          <Button type="submit" disabled={createCredential.isPending}>
            {createCredential.isPending ? "Adding…" : "Add credential"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}
