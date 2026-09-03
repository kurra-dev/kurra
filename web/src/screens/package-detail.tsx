import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { formatBytes } from "@/lib/utils";
import {
  useArtifact,
  useDownloadArtifact,
  usePackageVersions,
  type ArtifactParams,
} from "@/lib/queries/packages";
import { useOCIImageTags, useOCIManifest } from "@/lib/queries/oci-images";
import type { ArtifactSummary, OCIManifestEntry } from "@/lib/types";
import {
  useSetGovernanceOverride,
  useClearGovernanceOverride,
} from "@/lib/queries/governance";
import { useEntitlements } from "@/lib/queries/org";
import type { GovernanceDecision } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Card, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";

// manifestPathPrefix is how a manifest row's Path is always shaped — see
// registry.Artifact.Path's doc — and is also the synthetic Path this
// screen builds for a tag selection, which has no cached_artifacts row
// of its own to read a real Path from (see manifestDigestOf's doc).
const manifestPathPrefix = "manifests/";

// manifestDigestOf returns path's digest when it's a manifest row
// ("manifests/sha256:…"), else "". Used both to detect "is the current
// selection a container/Helm image" and to drive the Layers panel's
// lookup — a manifest's structure is addressed by digest, not by the
// tag a user happened to pick it through.
function manifestDigestOf(path: string | undefined): string {
  return path?.startsWith(manifestPathPrefix) ? path.slice(manifestPathPrefix.length) : "";
}

function ChecksumRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center justify-between gap-2 rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3 py-2">
      <div className="min-w-0">
        <div className="text-[10px] font-semibold uppercase tracking-wide text-text-muted">
          {label}
        </div>
        <code className="block truncate font-mono text-xs">{value}</code>
      </div>
      <Button
        type="button"
        size="sm"
        variant="outline"
        onClick={() => {
          navigator.clipboard?.writeText(value);
          toast.success("Copied to clipboard");
        }}
      >
        Copy
      </Button>
    </div>
  );
}

const GOVERNANCE_BADGE_VARIANT = {
  allow: "success",
  block: "danger",
  quarantine: "outline",
} as const;

// selectionKey/parseSelectionKey pack a version+path pair into the single
// string value Radix's Select needs — version alone isn't a unique row
// identity. Terraform's adapter is the sharpest example of why: its
// Artifact.Path is the whole opaque upstream download URL, one per OS/
// arch, so "hashicorp/random" v3.9.0 can have several cached rows that
// all share the version string but differ by path and platform (see
// internal/registry/registry.go's Artifact.Platform doc). Selecting by
// version text alone and always looking up path "" — what this screen
// did before this fix — 404s the moment a real row's path isn't empty.
// "\x1f" (unit separator) matches internal/catalog/postgres's own cursor
// encoding, chosen for the same reason: vanishingly unlikely to appear in
// either a version string or an upstream URL.
function selectionKey(version: string, path: string): string {
  return version + "\x1f" + path;
}

function parseSelectionKey(key: string): { version: string; path: string } {
  const [version, path = ""] = key.split("\x1f");
  return { version: version ?? "", path };
}

// groupKey is what the Version selector actually groups/identifies rows
// by: the real version when the ecosystem sets one, falling back to path
// when it doesn't. npm/PyPI/docker/helm never set Version at all
// (registry.Artifact.Version's doc — a real cached row's version is
// legitimately "" for these), so grouping by the raw version string
// collapsed every one of a repo's manifests/blobs into one blank entry;
// path is always the real distinguishing identity there (a manifest or
// blob digest). Every ecosystem that does set a real version (nuget,
// maven, cargo, go modules, Terraform) is completely unaffected — this
// only changes behavior when version is already empty.
function groupKey(v: { version: string; path: string }): string {
  return v.version || v.path;
}

// distinctVersions collapses versionList (one row per cached
// ecosystem/name/version/path) down to one entry per groupKey, keeping
// each group's first (most-recently-cached) row — that's what the
// Version selector offers; picking among rows that share a group is the
// Platform selector's job below. Exported (along with its siblings) so
// this selection logic is unit-testable without driving a real Radix
// Select open/close in jsdom, which needs more DOM shims than it's
// worth chasing in a test.
export function distinctVersions(list: ArtifactSummary[]): ArtifactSummary[] {
  const seen = new Set<string>();
  const out: ArtifactSummary[] = [];
  for (const v of list) {
    const key = groupKey(v);
    if (!seen.has(key)) {
      seen.add(key);
      out.push(v);
    }
  }
  return out;
}

// rowsForVersion's `version` argument is really a groupKey (see above) —
// callers passing a real, non-empty version string get exactly the same
// result either way, since groupKey only ever falls back to path when
// version is empty.
export function rowsForVersion(list: ArtifactSummary[], version: string): ArtifactSummary[] {
  return list.filter((v) => groupKey(v) === version);
}

// platformLabel prefers the real platform value the backend now records
// (see registry.Artifact.Platform's doc) and only falls back to guessing
// a filename out of path for rows cached before that existed. Doubles as
// the Version selector's own label fallback for a blank version (see
// versionLabel) — the same "last path segment, else the raw path" guess
// reads just as sensibly there (a digest, a tarball filename) as it does
// for an actual platform archive name.
export function platformLabel(v: ArtifactSummary): string {
  if (v.platform) return v.platform;
  const segments = v.path.split("/").filter(Boolean);
  return segments[segments.length - 1] || v.path || "(unspecified)";
}

// displayPath strips a leading "http://"/"https://" for the Metadata
// card's Path field. Terraform's Path is the full opaque upstream
// download URL (see registry.Artifact.Path's doc) — the scheme is dead
// weight for a human scanning the field, and every other ecosystem's
// Path (a filename, a manifest/blob digest) never had one to strip
// anyway. Display-only: the underlying path value used for version
// selection/lookup (selectionKey, groupKey, the artifact query itself)
// is never touched.
export function displayPath(path: string): string {
  return path.replace(/^https?:\/\//, "");
}

// versionLabel is what the Version selector displays — the real version
// when there is one, never a blank string.
export function versionLabel(v: ArtifactSummary): string {
  return v.version || platformLabel(v);
}

export function PackageDetail({
  params,
  onVersionChange,
}: {
  params: ArtifactParams;
  onVersionChange?: (version: string, path: string) => void;
}) {
  const { me } = useAuth();
  const versions = usePackageVersions(me.tenant.id, {
    ecosystem: params.ecosystem,
    name: params.name,
  });
  const versionList = versions.data?.pages.flatMap((page) => page.data) ?? [];

  // The tag a docker/helm image was actually pulled by — see
  // useOCIImageTags's doc for why this, not versionList above, is the
  // real "version" a container image has. Harmless empty result for
  // every non-OCI ecosystem. Most-recently-resolved first (see
  // ociimage.Store.ListTags's doc), so tagList[0] is a sensible default
  // the same way versionList[0] already is below.
  const tags = useOCIImageTags(me.tenant.id, { ecosystem: params.ecosystem, name: params.name });
  const tagList = tags.data?.data ?? [];
  const usingTags = tagList.length > 0;

  // A package can have thousands of cached versions — this selector is
  // how a user narrows down from "one row per package" (the browser
  // page) to a specific cached row's checksums/governance. It defaults
  // to the most-recently-resolved tag once known, falling back to the
  // most-recently-cached digest-grouped row for a repo with no known tag
  // (or any non-OCI ecosystem) — unless the URL already named a row
  // (params.version and/or params.path — checking version alone would
  // miss a direct link to a versionless ecosystem's row, npm/PyPI/
  // docker/helm, which only ever has path to name it by).
  const [selected, setSelected] = useState(
    params.version !== undefined || params.path !== undefined
      ? { version: params.version ?? "", path: params.path ?? "" }
      : undefined,
  );
  useEffect(() => {
    if (selected) return;
    // Wait to know whether a tag-based default exists before falling
    // back to versionList — picking a digest-grouped default first would
    // never get revisited once `selected` is set below.
    if (tags.isLoading) return;
    const firstTag = tagList[0];
    if (firstTag) {
      applySelection("", manifestPathPrefix + firstTag.manifest_digest);
      return;
    }
    const first = versionList[0];
    if (first) applySelection(first.version, first.path);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected, tags.isLoading, usingTags, versionList.length]);

  function applySelection(version: string, path: string) {
    setSelected({ version, path });
    onVersionChange?.(version, path);
  }

  // The tag name to show selected in the Version dropdown — derived
  // rather than tracked in its own state, so a direct link
  // (params.path=manifests/<digest>) that happens to match a known tag
  // highlights correctly with no extra wiring. Ambiguous only when two
  // tags share a digest (e.g. "latest" and "v1.2.3" on the same image),
  // in which case either name is equally correct — picks the first.
  const manifestDigest = manifestDigestOf(selected?.path);
  const currentTag = tagList.find((t) => t.manifest_digest === manifestDigest);

  function handleTagSelect(tagName: string) {
    const tag = tagList.find((t) => t.tag === tagName);
    if (tag) applySelection("", manifestPathPrefix + tag.manifest_digest);
  }

  // Picking a version resets to that group's first (most-recently-
  // cached) row — if it turns out to have more than one platform, the
  // Platform selector below lets the user narrow further without
  // resetting the version choice. groupKeyValue is a groupKey (see its
  // doc), not necessarily a real version string.
  function handleVersionSelect(groupKeyValue: string) {
    const first = rowsForVersion(versionList, groupKeyValue)[0];
    if (first) applySelection(first.version, first.path);
  }

  function handlePlatformSelect(key: string) {
    const next = parseSelectionKey(key);
    applySelection(next.version, next.path);
  }

  // Only the rows sharing the selected group — usually one row, so the
  // Platform selector stays hidden (see its render guard below).
  const platformRows = selected ? rowsForVersion(versionList, groupKey(selected)) : [];

  const artifact = useArtifact(
    me.tenant.id,
    { ...params, version: selected?.version, path: selected?.path },
    Boolean(selected),
  );
  // A manifest's structure (its layers, or a multi-arch index's child
  // manifests) is addressed by digest, not by ArtifactSummary's
  // ecosystem/version/path shape — see useOCIManifest's doc. Enabled
  // only once a manifest row (tag or digest) is actually selected;
  // stays disabled forever for every other ecosystem.
  const manifest = useOCIManifest(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, digest: manifestDigest },
    Boolean(manifestDigest),
  );
  const manifestEntries = manifest.data?.data ?? [];
  const entitlements = useEntitlements(me.organization.id);
  const setOverride = useSetGovernanceOverride(me.tenant.id);
  const clearOverride = useClearGovernanceOverride(me.tenant.id);
  const [reason, setReason] = useState("");
  const downloadArtifact = useDownloadArtifact(me.tenant.id);

  // Opens a fresh presigned url in a new tab rather than navigating the
  // console itself away — minted on click, not preloaded alongside the
  // rest of the detail page, so it's never stale by the time it's used.
  // "not_available" (see ArtifactDownload) means this tenant has no
  // S3-compatible bucket configured, or the store's copy of the blob was
  // evicted since it was catalogued — either way, a toast, not a link.
  function handleDownload() {
    if (!selected) return;
    downloadArtifact.mutate(
      { ecosystem: params.ecosystem, name: params.name, version: selected.version, path: selected.path },
      {
        onSuccess: (result) => {
          if (result.status === "ok") {
            window.open(result.url, "_blank", "noopener,noreferrer");
          } else {
            toast.error(result.reason);
          }
        },
        onError: (err) => toast.error(`Couldn't get a download link: ${(err as Error).message}`),
      },
    );
  }

  function applyDecision(decision: GovernanceDecision) {
    if (!selected) return;
    setOverride.mutate(
      { ecosystem: params.ecosystem, name: params.name, version: selected.version, decision, reason },
      {
        onSuccess: () => {
          toast.success(decision === "block" ? "Artifact blacklisted" : "Artifact isolated");
          setReason("");
        },
        onError: (err) => toast.error(`Couldn't update governance: ${(err as Error).message}`),
      },
    );
  }

  const versionSelector = (
    <div className="mb-4 flex flex-wrap items-center gap-2">
      <Label htmlFor="version-select" className="text-xs text-text-muted">
        {usingTags ? "Tag" : "Version"}
      </Label>
      {usingTags ? (
        // A docker/helm repo with at least one known tag — see
        // useOCIImageTags's doc for why this replaces the digest-grouped
        // selector below rather than feeding into it: a tag-addressed
        // pull was never cached, so most of these tags have no
        // ArtifactSummary row (and therefore no groupKey) at all.
        <Select
          value={currentTag?.tag ?? ""}
          onValueChange={handleTagSelect}
          disabled={tags.isLoading || tagList.length === 0}
        >
          <SelectTrigger id="version-select" className="w-[220px]">
            <SelectValue placeholder="Select a tag" />
          </SelectTrigger>
          <SelectContent>
            {tagList.map((t) => (
              <SelectItem key={t.tag} value={t.tag}>
                {t.tag}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      ) : (
        <>
          <Select
            value={selected ? groupKey(selected) : ""}
            onValueChange={handleVersionSelect}
            disabled={versions.isLoading || versionList.length === 0}
          >
            <SelectTrigger id="version-select" className="w-[220px]">
              <SelectValue placeholder="Select a version" />
            </SelectTrigger>
            <SelectContent>
              {distinctVersions(versionList).map((v) => {
                const key = groupKey(v);
                const count = rowsForVersion(versionList, key).length;
                const label = versionLabel(v);
                return (
                  <SelectItem key={key} value={key}>
                    {count > 1 ? `${label} (${count} platforms)` : label}
                  </SelectItem>
                );
              })}
            </SelectContent>
          </Select>

          {/* Some ecosystems cache more than one row per version —
              distinct platforms/architectures with distinct hashes, not
              distinct versions (Terraform's provider archives — see
              registry.Artifact.Platform's doc). Hidden whenever the
              selected version only has one cached row, the overwhelmingly
              common case. */}
          {platformRows.length > 1 && (
            <>
              <Label htmlFor="platform-select" className="text-xs text-text-muted">
                Platform
              </Label>
              <Select
                value={selected ? selectionKey(selected.version, selected.path) : ""}
                onValueChange={handlePlatformSelect}
              >
                <SelectTrigger id="platform-select" className="w-[220px]">
                  <SelectValue placeholder="Select a platform" />
                </SelectTrigger>
                <SelectContent>
                  {platformRows.map((v) => (
                    <SelectItem key={selectionKey(v.version, v.path)} value={selectionKey(v.version, v.path)}>
                      {platformLabel(v)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </>
          )}
        </>
      )}

      {!usingTags && versions.hasNextPage && (
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => versions.fetchNextPage()}
          disabled={versions.isFetchingNextPage}
        >
          {versions.isFetchingNextPage ? "Loading…" : "Load more versions"}
        </Button>
      )}
    </div>
  );

  if (versions.isLoading || tags.isLoading) {
    return <Skeleton className="h-64 w-full" />;
  }
  if (versionList.length === 0 && tagList.length === 0) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<Badge>{params.ecosystem}</Badge>} />
        <NotAvailableBanner reason="This package isn't in the cache — it may have been evicted, or never fetched." />
      </div>
    );
  }

  if (!selected || artifact.isLoading || (manifestDigest && manifest.isLoading)) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<Badge>{params.ecosystem}</Badge>} />
        {versionSelector}
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }
  // A manifest row (tag or digest) degrades gracefully instead of
  // bailing out here — see manifestDigest's doc: a tag-addressed pull is
  // never cached, so `artifact` legitimately finds nothing for most
  // real-world images, but there's still a real tag/digest/layers view
  // to render from `manifest` below. Every other row has no such
  // fallback source, so keeps today's exact "not in cache" behavior.
  if (!manifestDigest && (artifact.isError || !artifact.data)) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<Badge>{params.ecosystem}</Badge>} />
        {versionSelector}
        <NotAvailableBanner reason="This artifact isn't in the cache — it may have been evicted, or never fetched." />
      </div>
    );
  }

  // Defined for every ecosystem but a manifest row where kurra never
  // durably cached the bytes (see manifestDigest's doc above) — the
  // guard just above only bails out on a missing `a` for a *non*-
  // manifest row, so downstream rendering has to treat `a` as optional.
  const a = artifact.data;

  return (
    <div>
      <PageHeader
        title={a?.name ?? params.name}
        subtitle={
          currentTag
            ? `${params.ecosystem} · ${currentTag.tag}`
            : a?.version
              ? `${params.ecosystem} · v${a.version}`
              : params.ecosystem
        }
        action={
          <div className="flex items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={handleDownload}
              disabled={downloadArtifact.isPending || !a}
              title={!a ? "This image was pulled by tag and was never stored — nothing to download." : undefined}
            >
              {downloadArtifact.isPending ? "Preparing…" : "Download"}
            </Button>
            <Badge>{params.ecosystem}</Badge>
          </div>
        }
      />

      {versionSelector}

      <div className="grid gap-4 lg:grid-cols-2">
        <div className="space-y-4">
          {/* Image identity (tag/digest/media type) and Metadata
              (size/checksums/access stats) are independent, not
              either/or: a manifest row shows Image always, but also
              shows Metadata whenever `a` is defined — which happens
              whenever this same digest was *also* separately cached
              (a digest-addressed pull, or a push), on top of the more
              common tag-only-pulled case where it's never populated. */}
          {manifestDigest && (
            <Card>
              <CardTitle className="mb-3">Image</CardTitle>
              <dl className="grid grid-cols-2 gap-3 text-sm">
                <div className="col-span-2">
                  <dt className="text-text-muted">Digest</dt>
                  <dd className="break-all font-mono text-xs">{manifestDigest}</dd>
                </div>
                {currentTag && (
                  <div>
                    <dt className="text-text-muted">Resolved</dt>
                    <dd>{new Date(currentTag.resolved_at).toLocaleString()}</dd>
                  </div>
                )}
                {currentTag?.media_type && (
                  <div>
                    <dt className="text-text-muted">Media type</dt>
                    <dd className="font-mono text-xs">{currentTag.media_type}</dd>
                  </div>
                )}
              </dl>
              {!a && (
                <p className="mt-4 text-xs text-text-muted">
                  This image was pulled by tag and relayed straight through — kurra never stored its
                  own bytes, so there's no size/checksum/download history for it. Its layers below are
                  cached independently.
                </p>
              )}
            </Card>
          )}
          {a && (
            <Card>
              <CardTitle className="mb-3">Metadata</CardTitle>
              <dl className="grid grid-cols-2 gap-3 text-sm">
                {/* Versionless ecosystems (npm/PyPI's version already
                    lives in the filename below; docker/helm have no
                    version at all) have nothing else identifying this
                    exact row — Path is a container image's manifest/
                    blob digest, the one thing that actually names what's
                    on screen. Spans both columns: it can run long (a
                    "sha256:…" digest, a full Terraform provider archive
                    URL). Redundant with the Image card's own Digest
                    field above in manifest mode, but kept for every
                    other ecosystem this card is the only identity shown
                    for. */}
                <div className="col-span-2">
                  <dt className="text-text-muted">Path</dt>
                  <dd className="break-all font-mono text-xs">{a.path ? displayPath(a.path) : "(none)"}</dd>
                </div>
                <div>
                  <dt className="text-text-muted">Size</dt>
                  <dd>{formatBytes(a.size_bytes)}</dd>
                </div>
                {a.platform && (
                  <div>
                    <dt className="text-text-muted">Platform</dt>
                    <dd className="font-mono">{a.platform}</dd>
                  </div>
                )}
                <div>
                  <dt className="text-text-muted">Downloads</dt>
                  <dd>{a.download_count.toLocaleString()}</dd>
                </div>
                <div>
                  <dt className="text-text-muted">Cached</dt>
                  <dd>{new Date(a.cached_at).toLocaleString()}</dd>
                </div>
                <div>
                  <dt className="text-text-muted">Last accessed</dt>
                  <dd>{new Date(a.last_accessed_at).toLocaleString()}</dd>
                </div>
              </dl>

              <div className="mt-4 space-y-2">
                <ChecksumRow label="sha256" value={a.checksums.sha256} />
                <ChecksumRow label="sha1" value={a.checksums.sha1} />
                <ChecksumRow label="sri" value={a.checksums.sri} />
              </div>
            </Card>
          )}
        </div>

        <div className="space-y-4">
          {manifestDigest && (
            <Card>
              <CardTitle className="mb-3">Layers</CardTitle>
              {manifestEntries.length === 0 ? (
                <NotAvailableBanner reason="kurra hasn't recorded this manifest's structure yet." />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Role</TableHead>
                      <TableHead>Digest</TableHead>
                      <TableHead>Size</TableHead>
                      <TableHead>Vulnerabilities</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {manifestEntries.map((e: OCIManifestEntry) => (
                      <TableRow key={`${e.role}-${e.position}`}>
                        <TableCell className="whitespace-nowrap">
                          {e.role === "manifest" ? e.platform || "manifest" : e.role}
                        </TableCell>
                        <TableCell className="break-all font-mono text-xs">{e.digest}</TableCell>
                        <TableCell className="whitespace-nowrap">{formatBytes(e.size_bytes)}</TableCell>
                        <TableCell className="whitespace-nowrap text-text-muted">not scanned</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </Card>
          )}
          {a && (
            <>
              <Card>
                <CardTitle className="mb-3">Vulnerabilities</CardTitle>
                <NotAvailableBanner reason={a.vulnerabilities.reason} />
              </Card>
              <Card>
                <CardTitle className="mb-3">Attestations</CardTitle>
                <NotAvailableBanner reason={a.attestations.reason} />
              </Card>
            </>
          )}
        </div>
      </div>

      {a && (
        <div className="mt-4">
          <EnterprisePanel
            title="Governance"
            description="Blacklist or isolate this artifact to stop it being served further."
            unlocked={entitlements.data?.artifact_governance}
            loading={entitlements.isLoading}
            upsell="Upgrade to block or quarantine individual artifacts."
          >
            <div className="flex items-center gap-2">
              <span className="text-sm text-text-muted">Status:</span>
              <Badge variant={GOVERNANCE_BADGE_VARIANT[a.governance.decision]}>
                {a.governance.decision}
              </Badge>
              {a.governance.reasons && a.governance.reasons.length > 0 && (
                <span className="text-sm text-text-muted">
                  — {a.governance.reasons.join("; ")}
                </span>
              )}
            </div>

            {a.governance.decision === "allow" ? (
              <div className="mt-3 flex flex-wrap items-end gap-2">
                <div className="min-w-[200px] flex-1">
                  <Label htmlFor="governance-reason" className="text-xs">
                    Reason
                  </Label>
                  <Input
                    id="governance-reason"
                    value={reason}
                    onChange={(e) => setReason(e.target.value)}
                    placeholder="Why is this being flagged?"
                  />
                </div>
                <Button
                  variant="destructive"
                  size="sm"
                  disabled={setOverride.isPending}
                  onClick={() => applyDecision("block")}
                >
                  Blacklist
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={setOverride.isPending}
                  onClick={() => applyDecision("quarantine")}
                >
                  Isolate
                </Button>
              </div>
            ) : (
              <div className="mt-3">
                <ConfirmDeleteDialog
                  trigger={
                    <Button variant="outline" size="sm">
                      Clear override
                    </Button>
                  }
                  title="Clear governance override"
                  description={`This allows ${a.name} v${a.version} to be served again.`}
                  confirmLabel="Clear"
                  pending={clearOverride.isPending}
                  onConfirm={() =>
                    clearOverride.mutate(
                      { ecosystem: params.ecosystem, name: params.name, version: selected.version },
                      {
                        onSuccess: () => toast.success("Governance override cleared"),
                        onError: (err) =>
                          toast.error(`Couldn't clear override: ${(err as Error).message}`),
                      },
                    )
                  }
                />
              </div>
            )}
          </EnterprisePanel>
        </div>
      )}
    </div>
  );
}
