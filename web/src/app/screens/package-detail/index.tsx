// The package detail pane of the Search page: the right-hand side once a package is selected. Contract:
// screens/package-browser/README.md ("The detail seam"). It replicates web/'s screens/package-detail.
import { useState, type ReactNode } from "react";

import {
  DetailLayout,
  DetailLayoutBody,
  DetailLayoutHeader,
  DetailLayoutMain,
} from "@/components/detail-layout";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { SkeletonPanel, SkeletonRegion } from "@/components/skeleton";
import { toast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useDownloadArtifact } from "../../lib/queries/package-detail";
import { genericBody, multiFileBody, ociBody, type Body } from "./branches";
import {
  distinctVersions,
  groupKey,
  installCommand,
  isEcosystem,
  lastPathSegment,
  manifestPathPrefix,
  npmVersionFromFilename,
  parseSelectionKey,
  platformLabel,
  registryLabel,
  rowKey,
  rowVersion,
  rowsForVersion,
  selectionKey,
  versionLabel,
} from "./format";
import { PackageHeader, type HeaderActions } from "./header";
import { usePackageDetailMessages } from "./package-detail.messages";
import { GovernanceDialogs } from "./governance-actions";
import { governanceEntries, type GovernanceAction } from "./governance-entries";
import { ProvenanceSection } from "./provenance";
import { TrustSection } from "./trust";
import { UNKNOWN_PYPI, usePackageDetail } from "./use-package-detail";
import type { PickerItem } from "./picker-items";
import { Picker, VersionRow } from "./version-controls";

export interface PackageDetailPaneProps {
  /** Server ecosystem id (npm, pypi, docker, ...). */
  ecosystem: string;
  /** Package name; may contain "/" (scoped npm names, Maven coordinates). */
  name: string;
  /** Selected version, when the URL carries one. */
  version?: string;
  /** Selected artifact path within the version (may be empty). */
  path?: string;
  /** Which registry's copy, when two registries cached the same version and path. */
  storageKey?: string;
  /** The user picked another version: call it and the route replaces the URL (no history entry). */
  onVersionChange?: (
    version: string,
    path: string,
    storageKey?: string,
  ) => void;
}

// A 404 is an answer ("not cached"); anything else is a fault worth a Retry.
const isServerFault = (error: unknown) =>
  !(error instanceof APIError) || error.status >= 500;

const loadingShape = (
  <div className="grid gap-4">
    <SkeletonPanel lines={4} />
    <SkeletonPanel lines={3} />
  </div>
);

function Shell({ children }: { children: ReactNode }) {
  return (
    <div
      data-slot="package-detail"
      // Capped at the content width and centered in the pane, so on a very wide screen the detail does not hug the list.
      className="@container/vp mx-auto flex w-full min-w-0 max-w-content flex-col gap-4"
    >
      {children}
    </div>
  );
}

export function PackageDetailPane(props: PackageDetailPaneProps) {
  const t = usePackageDetailMessages();
  const apiError = useApiErrorCopy();
  const m = usePackageDetail(props);
  const download = useDownloadArtifact(m.tenantID);
  const [govAction, setGovAction] = useState<GovernanceAction | null>(null);
  const { ecosystem, name, selected } = m;
  const a = m.artifact.data;

  // Opens a fresh presigned URL in a new tab, minted on click so it is never stale. "not_available" (no bucket, or
  // the blob was evicted) is a normal 200 with a reason: a toast, not a link.
  const downloadRow = (version: string, path: string, storageKey?: string) =>
    download.mutate(
      { ecosystem, name, version, path, storage_key: storageKey },
      {
        onSuccess: (result) => {
          if (result.status === "ok") {
            window.open(result.url, "_blank", "noopener,noreferrer");
          } else {
            toast.error(t.downloadUnavailable);
          }
        },
        onError: (e) => toast.error(t.downloadFailed(apiError(e).reason)),
      },
    );

  if (m.versions.isError && isServerFault(m.versions.error)) {
    return (
      <Shell>
        <PackageHeader name={name} ecosystem={ecosystem} actions={null} />
        <InlineAlert
          tone="error"
          insertion="dynamic"
          title={t.loadErrorTitle}
          action={{ label: t.retry, onClick: () => void m.versions.refetch() }}
        >
          {apiError(m.versions.error).reason}
        </InlineAlert>
      </Shell>
    );
  }

  if (m.versions.isLoading || m.tags.isLoading) {
    return (
      <Shell>
        <PackageHeader name={name} ecosystem={ecosystem} actions={null} />
        <SkeletonRegion
          status="loading"
          label={t.loadingLabel}
          shape={loadingShape}
        >
          {null}
        </SkeletonRegion>
      </Shell>
    );
  }

  if (m.versionList.length === 0 && m.tagList.length === 0) {
    return (
      <Shell>
        <PackageHeader name={name} ecosystem={ecosystem} actions={null} />
        <EmptyState
          variant="no-results"
          level={3}
          title={t.notCachedTitle}
          description={t.notCachedBody}
        />
      </Shell>
    );
  }

  // ---- Version pickers: the old screen's three shapes (PyPI groups, image tags, cached versions) ----
  const loadMore = {
    hasMore: m.versions.hasNextPage,
    loadingMore: m.versions.isFetchingNextPage,
    onLoadMore: () => void m.versions.fetchNextPage(),
  };
  // A multi-arch image: its operating system and architecture choose which image's Dockerfile steps show below.
  const imagePlatformPicker = m.isImageIndex ? (
    <span className="inline-flex flex-wrap items-center gap-3">
      <span className="text-small text-fg-muted">{t.platformLabel}</span>
      <Picker
        label={t.platformLabel}
        items={m.platforms.map((p) => {
          const label = p.platform || p.digest;
          return {
            key: p.digest,
            label:
              p.image_size_bytes === undefined
                ? t.platformNotPulled(label)
                : label,
          };
        })}
        value={m.platformDigest}
        placeholder={t.selectPlatform}
        onSelect={m.setPlatformDigest}
      />
    </span>
  ) : null;
  let versionRow: ReactNode;
  if (m.isPyPI) {
    versionRow = (
      <VersionRow
        label={t.versionLabel}
        items={m.pypiVersions.map((v) => ({
          key: v,
          label: v === UNKNOWN_PYPI ? t.unknownVersion : v,
        }))}
        value={m.selectedPyPIVersion}
        placeholder={t.selectVersion}
        disabled={m.pypiVersions.length === 0}
        onSelect={(v) => {
          const first = m.pypiRows.find(
            (r) => (r.parsed.version || UNKNOWN_PYPI) === v,
          );
          if (first)
            m.applySelection(first.version, first.path, first.storage_key);
        }}
        {...loadMore}
      />
    );
  } else if (m.usingTags) {
    versionRow = (
      <VersionRow
        label={t.tagLabel}
        items={m.tagList.map((x) => ({ key: x.tag, label: x.tag }))}
        value={m.currentTag?.tag ?? ""}
        placeholder={t.selectTag}
        onSelect={(tag) => {
          const found = m.tagList.find((x) => x.tag === tag);
          if (found)
            m.applySelection("", manifestPathPrefix + found.manifest_digest);
        }}
      >
        {imagePlatformPicker}
      </VersionRow>
    );
  } else {
    const items: PickerItem[] = distinctVersions(m.versionList).map((v) => {
      const key = groupKey(v);
      const inGroup = rowsForVersion(m.versionList, key);
      // Terraform's SHASUMS and signature rows share a group but are not platforms.
      // Counted by file: two registries' copies of one file are still one file.
      const files = (rows: typeof inGroup) =>
        new Set(rows.map((r) => selectionKey(r.version, r.path))).size;
      const isTerraform = isEcosystem(ecosystem, "terraform");
      const count = isTerraform
        ? files(inGroup.filter((r) => r.platform))
        : files(inGroup);
      const label =
        rowVersion(ecosystem, name, v) ||
        versionLabel(v, t.unspecifiedPlatform);
      return {
        key,
        label:
          count > 1
            ? isTerraform
              ? t.versionWithPlatforms(label, count)
              : t.versionWithFiles(label, count)
            : label,
      };
    });
    // Two registries caching one file is the only reason a picker row can repeat: it then chooses a registry.
    const registryChoice =
      new Set(m.platformRows.map((v) => v.path)).size === 1;
    const platformItems: PickerItem[] = m.platformRows.map((v) => {
      const label = platformLabel(v, t.unspecifiedPlatform);
      if (!m.dups.has(selectionKey(v.version, v.path)))
        return { key: rowKey(v, m.dups), label };
      const registry = registryLabel(v, t.unknownRegistry);
      return {
        key: rowKey(v, m.dups),
        label: registryChoice ? registry : t.fileFromRegistry(label, registry),
      };
    });
    versionRow = (
      <VersionRow
        label={t.versionLabel}
        items={items}
        value={selected ? groupKey(selected) : ""}
        placeholder={t.selectVersion}
        onSelect={(key) => {
          const first = rowsForVersion(m.versionList, key)[0];
          if (first)
            m.applySelection(first.version, first.path, first.storage_key);
        }}
        {...loadMore}
      >
        {imagePlatformPicker}
        {/* Some ecosystems cache several rows per version, one per platform. Hidden for the common single-row case,
            and for terraform, maven and go, whose tables already show every row. */}
        {m.platformRows.length > 1 && !m.isMultiFile ? (
          <span className="inline-flex flex-wrap items-center gap-3">
            <span className="text-small text-fg-muted">
              {registryChoice ? t.registryControlLabel : t.platformLabel}
            </span>
            <Picker
              label={registryChoice ? t.registryControlLabel : t.platformLabel}
              items={platformItems}
              value={
                selected
                  ? selectionKey(
                      selected.version,
                      selected.path,
                      selected.storageKey,
                    )
                  : ""
              }
              placeholder={t.selectPlatform}
              onSelect={(key) => {
                const next = parseSelectionKey(key);
                m.applySelection(next.version, next.path, next.storageKey);
              }}
            />
          </span>
        ) : null}
      </VersionRow>
    );
  }

  const header = (actions: HeaderActions | null) => (
    <PackageHeader
      name={a?.name ?? name}
      ecosystem={m.displayEcosystem}
      upstream={m.upstream}
      version={
        selected
          ? rowVersion(ecosystem, name, selected) || undefined
          : undefined
      }
      decision={a?.governance.decision}
      actions={actions}
    />
  );

  const waiting =
    !selected ||
    (!m.manifestDigest && m.artifact.isLoading) ||
    (m.manifestDigest !== "" && m.manifest.isLoading);
  if (waiting) {
    return (
      <Shell>
        {header(null)}
        {versionRow}
        <SkeletonRegion
          status="loading"
          label={t.loadingLabel}
          shape={loadingShape}
        >
          {null}
        </SkeletonRegion>
      </Shell>
    );
  }

  // A manifest row (tag or digest) degrades gracefully: a tag-addressed pull is never cached, so the artifact
  // legitimately 404s but there is still a tag, digest and layers view. Every other row has no such fallback.
  if (!m.manifestDigest && (m.artifact.isError || !a)) {
    const fault = m.artifact.isError && isServerFault(m.artifact.error);
    return (
      <Shell>
        {header(null)}
        {versionRow}
        {fault ? (
          <InlineAlert
            tone="error"
            insertion="dynamic"
            title={t.loadErrorTitle}
            action={{
              label: t.retry,
              onClick: () => void m.artifact.refetch(),
            }}
          >
            {apiError(m.artifact.error).reason}
          </InlineAlert>
        ) : (
          <EmptyState
            variant="no-results"
            level={3}
            title={t.selectionNotCachedTitle}
            description={t.selectionNotCachedBody}
          />
        )}
      </Shell>
    );
  }

  // The real semver for the install command: a row's version is blank for npm and PyPI.
  const installVersion = m.isNpm
    ? npmVersionFromFilename(name, lastPathSegment(selected.path))
    : m.isPyPI
      ? m.selectedPyPIVersion === UNKNOWN_PYPI
        ? ""
        : m.selectedPyPIVersion
      : m.currentTag?.tag || a?.version || "";

  const governanceUnavailable = !m.canWriteGovernance
    ? t.needGovernanceWrite
    : !m.entitlements.isLoading && !m.entitled("artifact_governance")
      ? t.needGovernanceEntitlement
      : undefined;

  const actions: HeaderActions = {
    onDownload: () =>
      downloadRow(selected.version, selected.path, selected.storageKey),
    downloading: download.isPending,
    downloadDisabled: !a,
    downloadTitle: !a ? t.downloadTagOnly : undefined,
    installCommand: installCommand(ecosystem, name, installVersion),
    governance: a
      ? governanceEntries(
          a.governance,
          (selected.version ?? "") === "" ? "package" : "version",
          t,
        )
      : [],
    onGovernance: setGovAction,
    governanceUnavailable,
  };

  const rowDownload = {
    onDownload: downloadRow,
    pending: download.isPending
      ? {
          version: download.variables?.version ?? "",
          path: download.variables?.path ?? "",
          storageKey: download.variables?.storage_key,
        }
      : undefined,
  };
  const body: Body = m.isMultiFile
    ? multiFileBody(m, a, rowDownload, t)
    : m.isOCI
      ? ociBody(m, a, rowDownload, t)
      : genericBody(m, a, rowDownload, t);

  return (
    <Shell>
      <DetailLayout>
        <DetailLayoutHeader className="gap-4">
          {header(actions)}
          {m.isPyPI ? (
            <InlineAlert tone="warning" title={t.pypiGroupingTitle}>
              {t.pypiGrouping}
            </InlineAlert>
          ) : null}
          {m.isHelmChart ? (
            <InlineAlert tone="info">{t.helmMechanics}</InlineAlert>
          ) : null}
          {m.copiesDiffer ? (
            <InlineAlert tone="warning" title={t.copiesDifferTitle}>
              {t.copiesDiffer}
            </InlineAlert>
          ) : null}
          {versionRow}
        </DetailLayoutHeader>
        {/* The sidebar goes beside the main column only from 1100px of pane, so the tables in it keep the width (720px)
            they need to show their column headers; below that it stacks under the main column. */}
        <DetailLayoutBody className="@cq-lg/vp:grid-cols-1 @cq-lg/vp:gap-x-0 @cq-lg/vp:gap-y-4 @min-[1100px]/vp:grid-cols-[minmax(0,1fr)_minmax(0,min(calc((100%-var(--detail-gap))*3/10),var(--detail-sidebar-max)))] @min-[1100px]/vp:gap-x-6 @min-[1100px]/vp:gap-y-0">
          <DetailLayoutMain className="flex flex-col gap-4">
            {body.main}
            {a ? <TrustSection m={m} artifact={a} /> : null}
            {a ? <ProvenanceSection artifact={a} /> : null}
          </DetailLayoutMain>
          {body.sidebar}
        </DetailLayoutBody>
      </DetailLayout>
      {a ? (
        <GovernanceDialogs
          m={m}
          a={a}
          action={govAction}
          onClose={() => setGovAction(null)}
        />
      ) : null}
    </Shell>
  );
}
