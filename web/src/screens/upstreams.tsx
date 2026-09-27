import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useUpstreams, useDeleteUpstream } from "@/lib/queries/upstreams";
import {
  useAptUpstreams,
  useDeleteAptUpstream,
} from "@/lib/queries/apt-upstreams";
import { useCredentials } from "@/lib/queries/credentials";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { EcosystemBadge } from "@/components/ecosystem-icon";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import type { UpstreamHealth } from "@/lib/types";

// UpstreamHealthBadge renders a rolling success/failure rate derived
// passively from real traffic (see internal/health's package doc) — never
// an active probe, so a freshly-added upstream with no traffic yet reads
// as "Not enough traffic yet", not a fabricated status.
function UpstreamHealthBadge({ health }: { health?: UpstreamHealth }) {
  if (!health || health.status === "unknown") {
    return <Badge variant="outline">Not enough traffic yet</Badge>;
  }
  const variant = (
    { ok: "success", degraded: "warning", down: "danger" } as const
  )[health.status];
  const label = { ok: "Healthy", degraded: "Degraded", down: "Down" }[
    health.status
  ];
  const total = health.successes + health.failures;
  return (
    <Badge
      variant={variant}
      title={`${health.successes}/${total} succeeded in the last ${Math.round(health.window_secs / 60)}m`}
    >
      {label}
    </Badge>
  );
}

// Docker/Helm hostname mirrors, plus Apt's own slug-addressed upstreams
// below — every other ecosystem has one fixed public upstream, configured
// via Credentials instead. See createUpstreamHandler's doc and the
// frontend implementation plan's scope notes on this deliberate
// wireframe deviation.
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
            ? `${upstreams.data.length} Docker/Helm mirror${upstreams.data.length === 1 ? "" : "s"} configured. See Credentials for every fixed-upstream ecosystem.`
            : "Where this tenant's cache pulls Docker/Helm images from"
        }
        action={
          <Button asChild>
            <Link to="/registry/upstreams/new">+ Add Upstream</Link>
          </Button>
        }
      />

      {upstreams.isLoading && <Skeleton className="h-40 w-full" />}

      {upstreams.data && upstreams.data.length === 0 && (
        <EmptyState
          title="No upstreams configured yet"
          description="Nothing is mirrored until a Docker or Helm upstream is added: every other ecosystem (npm, PyPI, and 5 more) is configured from Credentials instead, since it already has one fixed public registry."
          action={
            <Button asChild className="mt-1.5">
              <Link to="/registry/upstreams/new">+ Add Upstream</Link>
            </Button>
          }
        />
      )}

      {upstreams.data && upstreams.data.length > 0 && (
        <>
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
                      <EcosystemBadge ecosystem={up.ecosystem} />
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
                          {cred.username ? `, ${cred.username}` : ""}
                        </>
                      ) : (
                        <Link
                          to="/registry/credentials"
                          className="text-accent hover:underline"
                        >
                          None, add one
                        </Link>
                      )}
                    </TableCell>
                    <TableCell>
                      <UpstreamHealthBadge health={up.health} />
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
                        description={`This permanently removes "${up.hostname}". Anything already cached from it stays, but new requests stop resolving through this mirror.`}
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

      <AptUpstreamsSection
        tenantID={me.tenant.id}
        credentialByUpstreamID={credentialByUpstreamID}
      />
    </div>
  );
}

// AptUpstreamsSection is its own table, not merged into the Docker/Helm
// one above — apt_upstreams is a genuinely separate store/table
// server-side (see AptUpstream's doc), with different columns (Slug +
// Upstream base, not Hostname + Upstream host) and no shared "Health"
// concept, so forcing one shared table would mean either fabricating
// values for columns that don't apply, or a column set neither
// ecosystem fits cleanly.
function AptUpstreamsSection({
  tenantID,
  credentialByUpstreamID,
}: {
  tenantID: string;
  credentialByUpstreamID: Map<string, { scheme: string; username?: string }>;
}) {
  const upstreams = useAptUpstreams(tenantID);
  const deleteUpstream = useDeleteAptUpstream(tenantID);

  return (
    <div className="mt-8">
      <PageHeader
        level="panel"
        title="APT Upstreams"
        subtitle={
          upstreams.data
            ? `${upstreams.data.length} Debian/Ubuntu-style APT repositor${upstreams.data.length === 1 ? "y" : "ies"} mirrored`
            : "Debian/Ubuntu-style APT repositories this tenant mirrors"
        }
        action={
          <Button asChild variant="outline">
            <Link to="/registry/upstreams/new-apt">+ Add APT Upstream</Link>
          </Button>
        }
      />

      {upstreams.isLoading && <Skeleton className="h-32 w-full" />}

      {upstreams.data && upstreams.data.length === 0 && (
        <EmptyState
          title="No APT upstreams configured yet"
          description="Add one to mirror a Debian/Ubuntu-style repository: Debian and Ubuntu's own archives, or a private one."
          action={
            <Button asChild variant="outline" className="mt-1.5">
              <Link to="/registry/upstreams/new-apt">+ Add APT Upstream</Link>
            </Button>
          }
        />
      )}

      {upstreams.data && upstreams.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Slug</TableHead>
              <TableHead>Upstream base</TableHead>
              <TableHead>Credential</TableHead>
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
                  <TableCell>{up.name}</TableCell>
                  <TableCell className="font-mono text-xs">{up.slug}</TableCell>
                  <TableCell className="font-mono text-xs text-text-muted">
                    {up.upstream_base}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {cred ? (
                      <>
                        {cred.scheme}
                        {cred.username ? `, ${cred.username}` : ""}
                      </>
                    ) : (
                      <Link
                        to="/registry/credentials"
                        className="text-accent hover:underline"
                      >
                        None, add one
                      </Link>
                    )}
                  </TableCell>
                  <TableCell className="text-right">
                    <ConfirmDeleteDialog
                      trigger={
                        <Button
                          variant="destructive"
                          size="sm"
                          aria-label={`Remove ${up.name}`}
                        >
                          Remove
                        </Button>
                      }
                      title="Remove apt upstream"
                      description={`This permanently removes "${up.name}". Anything already cached from it stays, but new requests stop resolving through it.`}
                      confirmLabel="Remove"
                      pending={deleteUpstream.isPending}
                      onConfirm={() =>
                        deleteUpstream.mutate(up.id, {
                          onSuccess: () => toast.success(`Removed ${up.name}`),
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
      )}
    </div>
  );
}
