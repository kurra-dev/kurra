import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useUpstreams, useDeleteUpstream } from "@/lib/queries/upstreams";
import {
  useAptUpstreams,
  useDeleteAptUpstream,
} from "@/lib/queries/apt-upstreams";
import {
  useSlugUpstreams,
  useDeleteSlugUpstream,
} from "@/lib/queries/slug-upstreams";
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

// Docker/Helm hostname mirrors, plus the slug-addressed Apt/Composer/RPM
// upstreams below — every other ecosystem has one fixed public upstream, configured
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
      <ComposerUpstreamsSection
        tenantID={me.tenant.id}
        credentialByUpstreamID={credentialByUpstreamID}
      />
      <RpmUpstreamsSection
        tenantID={me.tenant.id}
        credentialByUpstreamID={credentialByUpstreamID}
      />
    </div>
  );
}

type SlugUpstreamRow = {
  id: string;
  name: string;
  slug: string;
  upstream_base: string;
  kind?: string;
};

type CredentialSummary = { scheme: string; username?: string };

// Apt, Composer and RPM are each their own table/store server-side
// (slug-addressed, not hostname-addressed — see AptUpstream's doc), so
// they render as their own section rather than merging into the
// Docker/Helm table above, which has hostname/health columns none of them
// fit. The three sections share this one presentation: each wrapper owns
// its ecosystem's hooks and passes the results in. Composer/RPM rows also
// carry a kind (mirror/published), shown as an extra column.
function SlugUpstreamsSection({
  title,
  noun,
  description,
  emptyDescription,
  addTo,
  addLabel,
  showKind,
  rows,
  isLoading,
  deleting,
  onDelete,
  credentialByUpstreamID,
}: {
  title: string;
  noun: string;
  description: string;
  emptyDescription: string;
  addTo:
    | "/registry/upstreams/new-apt"
    | "/registry/upstreams/new-composer"
    | "/registry/upstreams/new-rpm";
  addLabel: string;
  showKind: boolean;
  rows: SlugUpstreamRow[] | undefined;
  isLoading: boolean;
  deleting: boolean;
  onDelete: (id: string, name: string) => void;
  credentialByUpstreamID: Map<string, CredentialSummary>;
}) {
  return (
    <div className="mt-8">
      <PageHeader
        level="panel"
        title={title}
        subtitle={
          rows
            ? `${rows.length} ${description}`
            : description
        }
        action={
          <Button asChild variant="outline">
            <Link to={addTo}>{addLabel}</Link>
          </Button>
        }
      />

      {isLoading && <Skeleton className="h-32 w-full" />}

      {rows && rows.length === 0 && (
        <EmptyState
          title={`No ${noun} upstreams configured yet`}
          description={emptyDescription}
          action={
            <Button asChild variant="outline" className="mt-1.5">
              <Link to={addTo}>{addLabel}</Link>
            </Button>
          }
        />
      )}

      {rows && rows.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Slug</TableHead>
              {showKind && <TableHead>Kind</TableHead>}
              <TableHead>Upstream base</TableHead>
              <TableHead>Credential</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((up) => {
              const cred = credentialByUpstreamID.get(up.id);
              const published = up.kind === "published";
              return (
                <TableRow key={up.id}>
                  <TableCell>{up.name}</TableCell>
                  <TableCell className="font-mono text-xs">{up.slug}</TableCell>
                  {showKind && (
                    <TableCell>
                      <Badge variant="outline">{up.kind ?? "mirror"}</Badge>
                    </TableCell>
                  )}
                  <TableCell className="font-mono text-xs text-text-muted">
                    {published ? "—" : up.upstream_base}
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
                      title={`Remove ${noun} upstream`}
                      description={`This permanently removes "${up.name}". Anything already cached from it stays, but new requests stop resolving through it.`}
                      confirmLabel="Remove"
                      pending={deleting}
                      onConfirm={() => onDelete(up.id, up.name)}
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

function removeHandlers(mutate: (id: string, opts: {
  onSuccess: () => void;
  onError: (err: unknown) => void;
}) => void) {
  return (id: string, name: string) =>
    mutate(id, {
      onSuccess: () => toast.success(`Removed ${name}`),
      onError: (err) =>
        toast.error(`Couldn't remove upstream: ${(err as Error).message}`),
    });
}

function AptUpstreamsSection({
  tenantID,
  credentialByUpstreamID,
}: {
  tenantID: string;
  credentialByUpstreamID: Map<string, CredentialSummary>;
}) {
  const upstreams = useAptUpstreams(tenantID);
  const del = useDeleteAptUpstream(tenantID);
  return (
    <SlugUpstreamsSection
      title="APT Upstreams"
      noun="apt"
      description={`Debian/Ubuntu-style APT repositor${upstreams.data?.length === 1 ? "y" : "ies"} mirrored`}
      emptyDescription="Add one to mirror a Debian/Ubuntu-style repository: Debian and Ubuntu's own archives, or a private one."
      addTo="/registry/upstreams/new-apt"
      addLabel="+ Add APT Upstream"
      showKind={false}
      rows={upstreams.data}
      isLoading={upstreams.isLoading}
      deleting={del.isPending}
      onDelete={removeHandlers(del.mutate)}
      credentialByUpstreamID={credentialByUpstreamID}
    />
  );
}

function ComposerUpstreamsSection({
  tenantID,
  credentialByUpstreamID,
}: {
  tenantID: string;
  credentialByUpstreamID: Map<string, CredentialSummary>;
}) {
  const upstreams = useSlugUpstreams("composer", tenantID);
  const del = useDeleteSlugUpstream("composer", tenantID);
  return (
    <SlugUpstreamsSection
      title="Composer Upstreams"
      noun="Composer"
      description={`Composer repositor${upstreams.data?.length === 1 ? "y" : "ies"} configured`}
      emptyDescription="Add one to mirror a Packagist-style Composer repository, or create a published one to host private packages."
      addTo="/registry/upstreams/new-composer"
      addLabel="+ Add Composer Upstream"
      showKind
      rows={upstreams.data}
      isLoading={upstreams.isLoading}
      deleting={del.isPending}
      onDelete={removeHandlers(del.mutate)}
      credentialByUpstreamID={credentialByUpstreamID}
    />
  );
}

function RpmUpstreamsSection({
  tenantID,
  credentialByUpstreamID,
}: {
  tenantID: string;
  credentialByUpstreamID: Map<string, CredentialSummary>;
}) {
  const upstreams = useSlugUpstreams("rpm", tenantID);
  const del = useDeleteSlugUpstream("rpm", tenantID);
  return (
    <SlugUpstreamsSection
      title="RPM Upstreams"
      noun="RPM"
      description={`RPM/yum repositor${upstreams.data?.length === 1 ? "y" : "ies"} configured`}
      emptyDescription="Add one to mirror an RPM/yum repository such as EPEL, or create a published one to host private packages."
      addTo="/registry/upstreams/new-rpm"
      addLabel="+ Add RPM Upstream"
      showKind
      rows={upstreams.data}
      isLoading={upstreams.isLoading}
      deleting={del.isPending}
      onDelete={removeHandlers(del.mutate)}
      credentialByUpstreamID={credentialByUpstreamID}
    />
  );
}
