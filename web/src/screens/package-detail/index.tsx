import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useArtifact,
  useArtifactDetails,
  useDownloadArtifact,
  usePackageVersions,
  type ArtifactParams,
} from "@/lib/queries/packages";
import {
  useOCIChartMetadata,
  useOCIImageHistory,
  useOCIImageTags,
  useOCIManifest,
} from "@/lib/queries/oci-images";
import { useSBOMStatus, useDownloadSBOM, useRetrySBOM } from "@/lib/queries/sbom";
import {
  useSetGovernanceOverride,
  useClearGovernanceOverride,
} from "@/lib/queries/governance";
import { useAdvisoryQuarantineVerdicts } from "@/lib/queries/advisories";
import { useEntitlements } from "@/lib/queries/org";
import type { GovernanceDecision } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { ActionsMenu } from "@/components/actions-menu";
import { EcosystemBadge } from "@/components/ecosystem-icon";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import { GroupingGapBanner, HelmMechanicsBanner } from "./banners";
import { AdvisoryQuarantinePanel } from "./advisory-quarantine-panel";
import { GenericSection } from "./generic-section";
import { GovernancePanel } from "./governance-panel";
import { MultiFileSection } from "./multi-file-section";
import { OCISection } from "./oci-section";
import { ProvenancePanel } from "./provenance-panel";
import { ReputationPanel } from "./reputation-panel";
import { TrustLedger } from "./trust-ledger";
import { VersionPicker } from "./version-picker";
import type { PyPIRow } from "./file-tables";
import {
  distinctVersions,
  groupKey,
  installCommand,
  manifestPathPrefix,
  MULTI_FILE_ECOSYSTEMS,
  npmVersionFromFilename,
  OCI_ECOSYSTEMS,
  parsePyPIFilename,
  parseSelectionKey,
  rowsForVersion,
  selectionKey,
  versionLabel,
  manifestDigestOf,
  lastPathSegment,
  platformLabel,
} from "./format";

// The generic-page's own pure selection/formatting/parsing helpers are
// re-exported here so callers (and this screen's own tests) keep using
// the same "@/screens/package-detail" import path — see ./format for
// their implementation and doc comments.
export {
  distinctVersions,
  rowsForVersion,
  platformLabel,
  versionLabel,
  displayPath,
  lastPathSegment,
  mavenClassifier,
  goFileRole,
  parsePyPIFilename,
} from "./format";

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

  const isOCI = OCI_ECOSYSTEMS.has(params.ecosystem);
  const isMultiFile = MULTI_FILE_ECOSYSTEMS.has(params.ecosystem);
  const isPyPI = params.ecosystem === "pypi";

  // PyPI's reconstructed groups (see parsePyPIFilename) — built from the
  // raw, ungrouped versionList, since groupKey's path-fallback is exactly
  // the bug this reconstruction routes around. Harmless empty arrays for
  // every other ecosystem.
  const pypiRows: PyPIRow[] = isPyPI
    ? versionList.map((v) => ({ ...v, parsed: parsePyPIFilename(params.name, lastPathSegment(v.path)) }))
    : [];
  const pypiVersions = Array.from(new Set(pypiRows.map((r) => r.parsed.version || "(unknown)")));
  const selectedPyPIVersion = selected
    ? pypiRows.find((r) => r.path === selected.path)?.parsed.version || "(unknown)"
    : "";
  const pypiGroupRows = pypiRows.filter(
    (r) => (r.parsed.version || "(unknown)") === selectedPyPIVersion,
  );

  function handlePyPIVersionSelect(version: string) {
    const first = pypiRows.find((r) => (r.parsed.version || "(unknown)") === version);
    if (first) applySelection(first.version, first.path);
  }

  // The rows (and, per row, the extra ArtifactDetail lookup for its
  // checksum — see useArtifactDetails's doc) the multi-file tables below
  // render — terraform/maven/go's real platformRows, or PyPI's
  // reconstructed group. Called unconditionally (every render, regardless
  // of ecosystem) per the rules of hooks; an empty rows array for every
  // other ecosystem is a no-op.
  const multiFileRows = isMultiFile ? platformRows : isPyPI ? pypiGroupRows : [];
  const multiFileDetails = useArtifactDetails(
    me.tenant.id,
    params.ecosystem,
    params.name,
    multiFileRows.map((r) => ({ version: r.version, path: r.path })),
  );

  // A cached SHASUMS/signature file (terraformProviderVerificationFileHandler)
  // shares its version group with the real per-platform archives but
  // carries no Platform (one pair covers every platform of a version,
  // not one — see registry.Artifact.Platform's doc) — the one thing that
  // tells them apart here. Split out of platformRows/multiFileDetails
  // (kept index-aligned via the same map) so the Platforms table/count
  // below only ever see real platform archives, and the Signature
  // verification card gets the verification files instead.
  const terraformIndexedRows = platformRows.map((row, i) => ({
    row,
    detail: multiFileDetails[i] ?? { isLoading: true },
  }));
  const terraformPlatformRows = terraformIndexedRows.filter((x) => x.row.platform);
  const terraformVerificationRows = terraformIndexedRows.filter((x) => !x.row.platform);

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
  // The image's real compressed size: config blob + every layer blob,
  // per the OCI manifest itself — never the manifest JSON document's own
  // (tiny) byte count, which is all cached_artifacts.size_bytes reflects
  // for a manifest row. Stays 0 for a multi-arch index (its entries are
  // all role "manifest", one per child platform, each sized separately)
  // — there's no single "compressed size" for an index, so the Metadata
  // card below hides the field rather than showing a misleading number.
  const imageSizeBytes = manifestEntries
    .filter((e) => e.role === "config" || e.role === "layer")
    .reduce((sum, e) => sum + e.size_bytes, 0);

  // The image config blob's own digest — history is keyed by it, not by
  // the manifest digest (see OCIImageHistoryEntry's doc): a config blob's
  // "history" array is a property of its own content. Docker-only: Helm's
  // OCI config schema has no "history" field, so there's nothing to show
  // in the Chart contents table.
  const configDigest = manifestEntries.find((e) => e.role === "config")?.digest ?? "";
  // Whether this specific manifest is a Helm chart, not whether the
  // upstream's Ecosystem happens to say "helm" (params.ecosystem) — a
  // registry like ghcr.io serves both container images and Helm charts
  // under the same hostname, so an upstream commonly stays labeled
  // "docker" while still fronting real charts (see backend counterpart,
  // internal/api/oci_image_history.go's maybeRecordOCIConfigMetadata).
  // The config entry's own media type is the one signal that actually
  // tells them apart. Stays false until the manifest itself has loaded,
  // same posture as configDigest above.
  const isHelmChart = manifestEntries.some(
    (e) => e.role === "config" && e.media_type === "application/vnd.cncf.helm.config.v1+json",
  );
  // What the page actually shows as this artifact's ecosystem — usually
  // params.ecosystem (the route/upstream label), except a real Helm
  // chart pulled through a "docker"-labeled upstream, where showing
  // "docker" next to a Chart metadata card would be its own visible
  // inconsistency. No effect for any non-OCI ecosystem (isHelmChart is
  // always false there).
  const displayEcosystem = isHelmChart ? "helm" : params.ecosystem;
  const history = useOCIImageHistory(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, config_digest: configDigest },
    Boolean(configDigest) && !isHelmChart,
  );
  // The history array's non-empty-layer entries line up 1:1, in order,
  // with the manifest's own layer entries (see OCIImageHistoryEntry's
  // doc) — empty_layer entries (ENV/CMD/LABEL/...) are dropped before
  // zipping, since they have no corresponding OCIManifestEntry at all.
  const layerHistoryByPosition = new Map<number, string>();
  (history.data?.data ?? [])
    .filter((h) => !h.empty_layer)
    .forEach((h, i) => layerHistoryByPosition.set(i, h.created_by));

  // history's helm-only counterpart, keyed by the same config digest —
  // see useOCIChartMetadata's doc.
  const chartMetadata = useOCIChartMetadata(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, config_digest: configDigest },
    Boolean(configDigest) && isHelmChart,
  );

  // Enterprise-only automatic SBOM generation — keyed by the manifest
  // digest itself, not configDigest: an SBOM covers the whole image/
  // chart, not just its config blob. See enterprise/sbom.Trigger's doc.
  // ecosystem is params.ecosystem (the upstream's raw label), matching
  // how the backend's Trigger records it — the same choice
  // configDigest/history above already make, not displayEcosystem.
  const sbomFilter = { ecosystem: params.ecosystem, name: params.name, digest: manifestDigest };
  const sbomStatus = useSBOMStatus(me.tenant.id, sbomFilter, Boolean(manifestDigest));
  const downloadSBOM = useDownloadSBOM(me.tenant.id);
  const retrySBOM = useRetrySBOM(me.tenant.id);
  // Gated on the real resolved permission, not the display-only role
  // name — matches retryHandler's actual RequireAdminPermission check
  // (see api.ts's sbomRetry doc) exactly, including for a tenant's own
  // custom role that happens to bundle sbom:retry, not just the two
  // system roles that have it today (admin, security_manager).
  const canRetrySBOM = me.permissions.includes("sbom:retry");

  // A multi-arch index's own manifestEntries are role "manifest" — one per
  // platform, with no "config"/"layer" entries of their own to drive the
  // history column above. Clicking one of those rows expands it inline
  // by fetching *that* child's own structure+history, on the same digest-
  // keyed hooks as the top-level manifest — only one expanded at a time,
  // reset whenever the selected image itself changes so a stale child
  // doesn't linger after switching tags/digests.
  const [expandedChildDigest, setExpandedChildDigest] = useState<string | null>(null);
  useEffect(() => {
    setExpandedChildDigest(null);
  }, [manifestDigest]);
  const childManifest = useOCIManifest(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, digest: expandedChildDigest ?? "" },
    Boolean(expandedChildDigest),
  );
  const childEntries = childManifest.data?.data ?? [];
  const childConfigDigest = childEntries.find((e) => e.role === "config")?.digest ?? "";
  // Same content-derived signal as isHelmChart above, applied to the
  // expanded child manifest — a multi-arch index's children are always
  // container images in practice (Helm charts don't have per-platform
  // child manifests), but this stays correct rather than assumed.
  const childIsHelmChart = childEntries.some(
    (e) => e.role === "config" && e.media_type === "application/vnd.cncf.helm.config.v1+json",
  );
  const childHistory = useOCIImageHistory(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, config_digest: childConfigDigest },
    Boolean(childConfigDigest) && !childIsHelmChart,
  );
  const childLayerHistoryByPosition = new Map<number, string>();
  (childHistory.data?.data ?? [])
    .filter((h) => !h.empty_layer)
    .forEach((h, i) => childLayerHistoryByPosition.set(i, h.created_by));

  const entitlements = useEntitlements(me.organization.id);
  const setOverride = useSetGovernanceOverride(me.tenant.id);
  const clearOverride = useClearGovernanceOverride(me.tenant.id);
  // advisoryquarantine only ever has an opinion at npm's version-specific
  // grain (advisoryquarantine.Checker.Check's doc) — no point fetching
  // this tenant's whole verdict list for any other ecosystem's detail
  // page. The route itself only exists on an enterprise build; on OSS
  // this 404s harmlessly, same posture as every other enterprise-only
  // fetch in this file.
  const isNpm = params.ecosystem === "npm";
  const advisoryVerdicts = useAdvisoryQuarantineVerdicts(me.tenant.id, isNpm);
  // The one real backend build-provenance verification has today (see
  // provenance-panel.tsx's doc) — no other ecosystem's attestations is
  // ever Kind "slsa_provenance", so gating on ecosystem rather than
  // switching on Kind alone avoids a permanently "no provenance
  // attached" row on every ordinary proxied package's page. There's no
  // dedicated browse UI for self-published npm packages yet (see
  // the SLSA attestation design's known gap) — this only renders
  // for a direct link to one today.
  const isNpmPublished = params.ecosystem === "npm-published";
  const advisoryVerdict = advisoryVerdicts.data?.find(
    (v) => v.name === params.name && v.version === selected?.version,
  );
  const [reason, setReason] = useState("");
  const downloadArtifact = useDownloadArtifact(me.tenant.id);

  // Opens a fresh presigned url in a new tab rather than navigating the
  // console itself away — minted on click, not preloaded alongside the
  // rest of the detail page, so it's never stale by the time it's used.
  // "not_available" (see ArtifactDownload) means this tenant has no
  // S3-compatible bucket configured, or the store's copy of the blob was
  // evicted since it was catalogued — either way, a toast, not a link.
  // Takes version/path directly, not just `selected`, so the Signature
  // verification card's SHASUMS/signature rows (never the "selected" row
  // themselves) can trigger the same download flow.
  function downloadRow(version: string, path: string) {
    downloadArtifact.mutate(
      { ecosystem: params.ecosystem, name: params.name, version, path },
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
  function handleDownload() {
    if (!selected) return;
    downloadRow(selected.version, selected.path);
  }

  // focusGovernance is what the Actions menu's Isolate…/Denylist… items
  // do on click — see ActionsMenu.dc.html's key: neither acts instantly
  // (a reason is required), so both just bring the Governance card's own
  // Denylist/Isolate buttons into view and focus its reason field.
  function focusGovernance() {
    document.getElementById("governance-panel")?.scrollIntoView({ behavior: "smooth", block: "start" });
    document.getElementById("governance-reason")?.focus();
  }

  function applyDecision(decision: GovernanceDecision) {
    if (!selected) return;
    setOverride.mutate(
      { ecosystem: params.ecosystem, name: params.name, version: selected.version, decision, reason },
      {
        onSuccess: () => {
          toast.success(decision === "block" ? "Artifact denylisted" : "Artifact isolated");
          setReason("");
        },
        onError: (err) => toast.error(`Couldn't update governance: ${(err as Error).message}`),
      },
    );
  }

  // escalateToDenylist is the Governance panel's "Escalate to denylist"
  // action — turns a pending quarantine into a permanent denylist, unlike
  // applyDecision's initial Denylist/Isolate buttons: it carries the
  // original isolate reason forward rather than the (not rendered in this
  // branch) reason input, and gets its own toast copy.
  function escalateToDenylist() {
    if (!selected || !artifact.data) return;
    setOverride.mutate(
      {
        ecosystem: params.ecosystem,
        name: params.name,
        version: selected.version,
        decision: "block",
        reason: artifact.data.governance.reasons?.join("; ") ?? "",
      },
      {
        onSuccess: () => toast.success("Artifact escalated to denylist"),
        onError: (err) => toast.error(`Couldn't escalate: ${(err as Error).message}`),
      },
    );
  }

  function clearGovernanceOverride() {
    if (!selected) return;
    clearOverride.mutate(
      { ecosystem: params.ecosystem, name: params.name, version: selected.version },
      {
        onSuccess: () => toast.success("Governance override cleared"),
        onError: (err) => toast.error(`Couldn't clear override: ${(err as Error).message}`),
      },
    );
  }

  // PyPI drives its own version selector off the reconstructed groups
  // (see pypiVersions) rather than the generic groupKey-based one below —
  // groupKey's path-fallback is exactly the "one raw hash-path per file"
  // bug that reconstruction routes around.
  const versionSelector = isPyPI ? (
    <div className="mb-4 flex flex-wrap items-center gap-2">
      <Label htmlFor="version-select" className="text-xs text-text-muted">
        Version
      </Label>
      <VersionPicker
        id="version-select"
        items={pypiVersions.map((v) => ({ key: v, label: v }))}
        value={selectedPyPIVersion}
        onSelect={handlePyPIVersionSelect}
        placeholder="Select a version"
        totalLabel="versions"
        disabled={versions.isLoading || pypiVersions.length === 0}
      />
      {versions.hasNextPage && (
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
  ) : (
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
        <VersionPicker
          id="version-select"
          items={tagList.map((t) => ({ key: t.tag, label: t.tag }))}
          value={currentTag?.tag ?? ""}
          onSelect={handleTagSelect}
          placeholder="Select a tag"
          totalLabel="tags"
          disabled={tags.isLoading || tagList.length === 0}
        />
      ) : (
        <>
          <VersionPicker
            id="version-select"
            items={distinctVersions(versionList).map((v) => {
              const key = groupKey(v);
              const rowsInGroup = rowsForVersion(versionList, key);
              // Terraform's SHASUMS/signature rows share a version
              // group with the real platform archives but aren't
              // platforms themselves — see terraformVerificationRows'
              // doc — so they don't count toward "(N platforms)".
              const count =
                params.ecosystem === "terraform"
                  ? rowsInGroup.filter((r) => r.platform).length
                  : rowsInGroup.length;
              const label = versionLabel(v);
              const countNoun = params.ecosystem === "terraform" ? "platforms" : "files";
              return { key, label: count > 1 ? `${label} (${count} ${countNoun})` : label };
            })}
            value={selected ? groupKey(selected) : ""}
            onSelect={handleVersionSelect}
            placeholder="Select a version"
            totalLabel="versions"
            disabled={versions.isLoading || versionList.length === 0}
          />

          {/* Some ecosystems cache more than one row per version —
              distinct platforms/architectures with distinct hashes, not
              distinct versions (Terraform's provider archives — see
              registry.Artifact.Platform's doc). Hidden whenever the
              selected version only has one cached row, the overwhelmingly
              common case — and always for terraform/maven/go, whose
              Platforms/Files table below already shows every row for the
              selected version at once. */}
          {platformRows.length > 1 && !isMultiFile && (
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
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<EcosystemBadge ecosystem={params.ecosystem} />} />
        <NotAvailableBanner reason="This package isn't in the cache. It may have been evicted, or never fetched." />
      </div>
    );
  }

  // A manifest row (tag or digest) only ever needs `manifest` to render
  // — `artifact` legitimately 404s for a tag-addressed pull, since
  // that's never cached, and React Query's own retry backoff otherwise
  // left `artifact.isLoading` true for several seconds after `manifest`
  // had already resolved, stranding the whole page on this skeleton the
  // entire time (see the manifestDigest-degrades-gracefully comment
  // below — `a` is already optional throughout that branch, so there's
  // nothing further downstream actually waiting on `artifact` to
  // settle). Every other row still gates on `artifact` exactly as
  // before.
  if (!selected || (!manifestDigest && artifact.isLoading) || (manifestDigest && manifest.isLoading)) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<EcosystemBadge ecosystem={params.ecosystem} />} />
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
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<EcosystemBadge ecosystem={params.ecosystem} />} />
        {versionSelector}
        <NotAvailableBanner reason="This artifact isn't in the cache. It may have been evicted, or never fetched." />
      </div>
    );
  }

  // Defined for every ecosystem but a manifest row where kurra never
  // durably cached the bytes (see manifestDigest's doc above) — the
  // guard just above only bails out on a missing `a` for a *non*-
  // manifest row, so downstream rendering has to treat `a` as optional.
  const a = artifact.data;

  // The real semver to build "Copy install command" from — a?.version is
  // blank for npm/PyPI (see npmVersionFromFilename's doc), so each needs
  // its own reconstruction rather than trusting a?.version directly.
  const installVersion = isNpm
    ? npmVersionFromFilename(params.name, lastPathSegment(selected?.path ?? ""))
    : isPyPI
      ? (selectedPyPIVersion === "(unknown)" ? "" : selectedPyPIVersion)
      : currentTag?.tag || a?.version || "";

  return (
    <div>
      <PageHeader
        title={a?.name ?? params.name}
        subtitle={
          currentTag
            ? `${displayEcosystem} · ${currentTag.tag}`
            : a?.version
              ? // Go modules' real Version already carries its own "v"
              // prefix (e.g. "v0.9.1") — every other ecosystem that sets
              // one doesn't, so only add it when it isn't there already.
              `${displayEcosystem} · ${a.version.startsWith("v") ? a.version : `v${a.version}`}`
              : displayEcosystem
        }
        action={
          <div className="flex items-center gap-2">
            <ActionsMenu
              onDownload={handleDownload}
              downloadPending={downloadArtifact.isPending}
              downloadDisabled={downloadArtifact.isPending || !a}
              downloadTitle={!a ? "This image was pulled by tag and was never stored, so there's nothing to download." : undefined}
              installCommand={installCommand(params.ecosystem, params.name, installVersion)}
              onIsolate={focusGovernance}
              onDenylist={focusGovernance}
            />
            <EcosystemBadge ecosystem={displayEcosystem} />
          </div>
        }
      />

      {isPyPI && <GroupingGapBanner />}
      {isHelmChart && <HelmMechanicsBanner />}
      {versionSelector}

      {/* Three distinct shapes below, one per set of wireframes — not a
          single generic layout with parts hidden: PackageOCI.dc.html/
          PackageHelm.dc.html merge identity+size+checksum into one
          Metadata card followed by Layers/Chart contents, no separate
          "Image" card; PackageTerraform.dc.html (and maven/go, sharing
          its MultiFileSection) put the Platforms/Files table full-width
          above a Vulnerabilities(+Signature Verification, terraform
          only) row, rather than beside a Metadata card — a multi-file
          table's own rows are per-platform archives of the SAME
          version, not one row's own scan result; everything else
          (PackageSearch.dc.html's generic detail pane, and PyPI's
          reconstruction of it) keeps the original two-card grid. */}
      {isMultiFile ? (
        <MultiFileSection
          ecosystem={params.ecosystem}
          name={params.name}
          platformRows={platformRows}
          terraformPlatformRows={terraformPlatformRows}
          terraformVerificationRows={terraformVerificationRows}
          multiFileDetails={multiFileDetails}
          selected={selected}
          onSelect={applySelection}
          artifact={a}
          onDownloadRow={downloadRow}
        />
      ) : isOCI ? (
        <OCISection
          manifestDigest={manifestDigest}
          imageSizeBytes={imageSizeBytes}
          artifact={a}
          currentTag={currentTag}
          isHelmChart={isHelmChart}
          manifestEntries={manifestEntries}
          layerHistoryByPosition={layerHistoryByPosition}
          expandedChildDigest={expandedChildDigest}
          onExpandedChildDigestChange={setExpandedChildDigest}
          childManifestLoading={childManifest.isLoading}
          childEntries={childEntries}
          childIsHelmChart={childIsHelmChart}
          childLayerHistoryByPosition={childLayerHistoryByPosition}
          chartMetadata={chartMetadata}
          entitlements={entitlements}
          sbomStatus={sbomStatus}
          downloadSBOM={downloadSBOM}
          retrySBOM={retrySBOM}
          canRetrySBOM={canRetrySBOM}
          sbomFilter={sbomFilter}
        />
      ) : (
        <GenericSection
          isPyPI={isPyPI}
          pypiRows={pypiGroupRows}
          multiFileDetails={multiFileDetails}
          selected={selected}
          onSelect={applySelection}
          artifact={a}
        />
      )}

      {/* One consolidated module (PackageSearch.dc.html's .trust) —
          governance.decision is the one real enforcement outcome (an
          automated advisory-quarantine decision already flows into
          this same field, see AdvisoryQuarantinePanel's own doc), so
          it drives the verdict band every row below sits under. */}
      {a && (
        <TrustLedger verdict={a.governance.decision}>
          <GovernancePanel
            artifact={a}
            unlocked={entitlements.data?.artifact_governance}
            entitlementsLoading={entitlements.isLoading}
            reason={reason}
            onReasonChange={setReason}
            onSetDecision={applyDecision}
            settingDecision={setOverride.isPending}
            onEscalate={escalateToDenylist}
            onClearOverride={clearGovernanceOverride}
            clearingOverride={clearOverride.isPending}
          />

          {/* Read-only, unlike Governance above — reputation is a live,
              unreviewed heuristic guess with no persisted row and no
              override endpoint (see
              the reputation verdict plan), so
              there's nothing here to Denylist/Isolate/Clear the way
              Governance's own stored decision has. Absent entirely (not
              just empty) for a caller without governance:read — see
              lookupArtifactHandler — so no separate permission check is
              needed here. */}
          {a.reputation && (
            <ReputationPanel
              reputation={a.reputation}
              unlocked={entitlements.data?.typosquat_detection}
              entitlementsLoading={entitlements.isLoading}
            />
          )}

          {/* npm-only — see advisoryVerdicts' doc above. Rendered whenever
              the artifact resolved at all, regardless of decision, so an
              "allow" verdict is still visible (not just quarantine/block) —
              same "show the real state, don't hide a clean answer" posture
              as the Vulnerabilities card's own "no known advisories" state. */}
          {isNpm && (
            <AdvisoryQuarantinePanel
              artifact={a}
              verdict={advisoryVerdict}
              unlocked={entitlements.data?.advisory_quarantine}
              entitlementsLoading={entitlements.isLoading}
            />
          )}

          {isNpmPublished && (
            <ProvenancePanel
              attestations={a.attestations}
              unlocked={entitlements.data?.slsa_provenance}
              entitlementsLoading={entitlements.isLoading}
            />
          )}
        </TrustLedger>
      )}
    </div>
  );
}
