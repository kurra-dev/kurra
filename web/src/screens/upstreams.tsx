import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useUpstreams, useDeleteUpstream } from "@/lib/queries/upstreams";
import { useCredentials } from "@/lib/queries/credentials";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ProposedBanner } from "@/components/proposed-banner";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// Docker/Helm hostname mirrors only — every other ecosystem has one
// fixed public upstream, configured via Credentials instead. See
// createUpstreamHandler's doc and the frontend implementation plan's
// scope notes on this deliberate wireframe deviation.
export function Upstreams() {
  const { me } = useAuth();
  const upstreams = useUpstreams(me.tenant.id);
  const credentials = useCredentials(me.tenant.id);
  const deleteUpstream = useDeleteUpstream(me.tenant.id);

  // Matches RegistryOCIMirrors.dc.html's "Credential" column — the
  // credential.UpstreamID link (see internal/credential.Credential's
  // doc), not a guess: a mirror upstream with none configured yet
  // fetches anonymous, same as any other unauthenticated upstream.
  const credentialByUpstreamID = new Map(
    (credentials.data ?? [])
      .filter((c) => c.upstream_id)
      .map((c) => [c.upstream_id as string, c]),
  );

  return (
    <div>
      <PageHeader
        level="panel"
        title="Upstreams"
        subtitle={
          upstreams.data
            ? `${upstreams.data.length} configured — Docker/Helm mirrors only, see Credentials for every other ecosystem`
            : "Where this tenant's cache pulls Docker/Helm images from"
        }
        action={
          <Button asChild>
            <Link to="/registry/upstreams/new">+ Add upstream</Link>
          </Button>
        }
      />

      {upstreams.isLoading && <Skeleton className="h-40 w-full" />}

      {upstreams.data && upstreams.data.length === 0 && (
        <EmptyState
          title="No upstreams configured yet"
          description="Nothing is mirrored until a Docker or Helm upstream is added — every other ecosystem (npm, PyPI, and 5 more) is configured from Credentials instead, since it already has one fixed public registry."
          action={
            <Button asChild className="mt-1.5">
              <Link to="/registry/upstreams/new">+ Add upstream</Link>
            </Button>
          }
        />
      )}

      {upstreams.data && upstreams.data.length > 0 && (
        <>
          <ProposedBanner>
            The Health column (status, last fetch) isn&apos;t backed by any
            field on the upstream API yet — see the functional design §3.3 / §6.
            Shown as &quot;Not tracked&quot; rather than a fabricated status.
          </ProposedBanner>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Ecosystem</TableHead>
                <TableHead>Name</TableHead>
                <TableHead>Hostname</TableHead>
                <TableHead>Upstream host</TableHead>
                <TableHead>Credential</TableHead>
                <TableHead>Health</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {upstreams.data.map((up) => {
                const cred = credentialByUpstreamID.get(up.id);
                return (
                <TableRow key={up.id}>
                  <TableCell>
                    <Badge>{up.ecosystem}</Badge>
                  </TableCell>
                  <TableCell>{up.name}</TableCell>
                  <TableCell className="font-mono text-xs">
                    {up.hostname}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-text-muted">
                    {up.upstream_host}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {cred ? (
                      <>
                        {cred.scheme}
                        {cred.username ? ` — ${cred.username}` : ""}
                      </>
                    ) : (
                      <Link
                        to="/registry/credentials"
                        className="text-accent hover:underline"
                      >
                        None — add one
                      </Link>
                    )}
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">Not tracked</Badge>
                  </TableCell>
                  <TableCell className="text-right">
                    <ConfirmDeleteDialog
                      trigger={
                        <Button
                          variant="destructive"
                          size="sm"
                          aria-label={`Remove ${up.hostname}`}
                        >
                          Remove
                        </Button>
                      }
                      title="Remove upstream"
                      description={`This permanently removes "${up.hostname}" — anything already cached from it stays, but new requests stop resolving through this mirror.`}
                      confirmLabel="Remove"
                      pending={deleteUpstream.isPending}
                      onConfirm={() =>
                        deleteUpstream.mutate(up.id, {
                          onSuccess: () =>
                            toast.success(`Removed ${up.hostname}`),
                          onError: (err) =>
                            toast.error(
                              `Couldn't remove upstream: ${(err as Error).message}`,
                            ),
                        })
                      }
                    />
                  </TableCell>
                </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </>
      )}
    </div>
  );
}
