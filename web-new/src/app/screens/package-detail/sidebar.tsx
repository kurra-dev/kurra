import { useMemo } from "react";

import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { DetailLayoutPanel, DetailLayoutSidebar } from "@/components/detail-layout";

import type {
  ArtifactDetail,
  ArtifactSummary,
  OCIImageTag,
} from "../../lib/types-package-detail";
import { displayPath, formatBytes } from "./format";
import { packageDetailMessages as t } from "./package-detail.messages";
import { HashItem, Time } from "./parts";

const SIDEBAR_NAME = "Package details";

/** The facts of the selected row: when it was cached, its size and identity, its checksums. */
export function ArtifactFacts({
  artifact: a,
  ready = true,
}: {
  artifact?: ArtifactDetail;
  ready?: boolean;
}) {
  const status = ready ? "ready" : "loading";
  return (
    <DetailLayoutSidebar aria-label={SIDEBAR_NAME}>
      <DetailLayoutPanel
        title={t.cachedPanel}
        kind="cached-since"
        status={status}
        skeletonRows={3}
      >
        <DescriptionList>
          <DescriptionListItem term={t.cachedAt}>
            <Time iso={a?.cached_at} />
          </DescriptionListItem>
          <DescriptionListItem term={t.lastAccessed}>
            <Time iso={a?.last_accessed_at} />
          </DescriptionListItem>
          <DescriptionListItem term={t.pulls}>
            {a?.download_count.toLocaleString()}
          </DescriptionListItem>
        </DescriptionList>
      </DetailLayoutPanel>
      <DetailLayoutPanel
        title={t.sizePanel}
        kind="size"
        status={status}
        skeletonRows={3}
      >
        <DescriptionList>
          <DescriptionListItem
            term={t.path}
            mono
            truncate="middle"
            copy={
              a?.path
                ? { value: a.path, label: `Copy ${t.path.toLowerCase()}` }
                : undefined
            }
          >
            {a?.path ? displayPath(a.path) : t.noPath}
          </DescriptionListItem>
          <DescriptionListItem term={t.size}>
            {a ? formatBytes(a.size_bytes) : undefined}
          </DescriptionListItem>
          {a?.platform ? (
            <DescriptionListItem term={t.platform} mono>
              {a.platform}
            </DescriptionListItem>
          ) : null}
        </DescriptionList>
      </DetailLayoutPanel>
      <DetailLayoutPanel
        title={t.checksumsPanel}
        status={status}
        skeletonRows={3}
      >
        <DescriptionList>
          <HashItem term={t.sha256} value={a?.checksums.sha256} noun={t.sha256} />
          <HashItem term={t.sha1} value={a?.checksums.sha1} noun={t.sha1} />
          <HashItem term={t.sri} value={a?.checksums.sri} noun={t.sri} />
        </DescriptionList>
      </DetailLayoutPanel>
    </DetailLayoutSidebar>
  );
}

/** A container image or chart: identity is the manifest digest; size comes from its own layers. */
export function ManifestFacts({
  digest,
  sizeBytes,
  artifact: a,
  tag,
}: {
  digest: string;
  sizeBytes: number;
  artifact?: ArtifactDetail;
  tag?: OCIImageTag;
}) {
  return (
    <DetailLayoutSidebar aria-label={SIDEBAR_NAME}>
      <DetailLayoutPanel title={t.cachedPanel} kind="cached-since">
        <DescriptionList>
          {a ? (
            <>
              <DescriptionListItem term={t.cachedAt}>
                <Time iso={a.cached_at} />
              </DescriptionListItem>
              <DescriptionListItem term={t.lastAccessed}>
                <Time iso={a.last_accessed_at} />
              </DescriptionListItem>
              <DescriptionListItem term={t.pulls}>
                {a.download_count.toLocaleString()}
              </DescriptionListItem>
            </>
          ) : (
            <>
              <DescriptionListItem term={t.resolved}>
                <Time iso={tag?.resolved_at} />
              </DescriptionListItem>
              <DescriptionListItem term={t.mediaType} mono truncate="middle">
                {tag?.media_type}
              </DescriptionListItem>
            </>
          )}
        </DescriptionList>
      </DetailLayoutPanel>
      <DetailLayoutPanel title={t.sizePanel} kind="size">
        <DescriptionList>
          <DescriptionListItem
            term={t.manifestDigest}
            mono
            truncate="middle"
            copy={{ value: digest, label: `Copy ${t.manifestDigest.toLowerCase()}` }}
          >
            {digest}
          </DescriptionListItem>
          {sizeBytes > 0 ? (
            <DescriptionListItem term={t.compressedSize}>
              {formatBytes(sizeBytes)}
            </DescriptionListItem>
          ) : null}
        </DescriptionList>
      </DetailLayoutPanel>
      {a ? (
        <DetailLayoutPanel title={t.checksumsPanel}>
          <DescriptionList>
            <HashItem term={t.sha256} value={a.checksums.sha256} noun={t.sha256} />
          </DescriptionList>
        </DetailLayoutPanel>
      ) : null}
    </DetailLayoutSidebar>
  );
}

/** The rollup every multi-file ecosystem's table sits beside. */
export function VersionSummary({
  ecosystem,
  name,
  rows,
}: {
  ecosystem: string;
  name: string;
  rows: ArtifactSummary[];
}) {
  const latest = useMemo(
    () => rows.reduce((l, r) => (r.cached_at > l ? r.cached_at : l), ""),
    [rows],
  );
  const total = rows.reduce((sum, r) => sum + r.download_count, 0);
  const termFor =
    ecosystem === "terraform"
      ? t.namespace
      : ecosystem === "go"
        ? t.module
        : t.groupArtifact;
  return (
    <DetailLayoutSidebar aria-label={SIDEBAR_NAME}>
      <DetailLayoutPanel title={t.summaryPanel}>
        <DescriptionList>
          {ecosystem === "terraform" ? (
            <DescriptionListItem term={termFor}>
              {name.split("/")[0]}
            </DescriptionListItem>
          ) : (
            <DescriptionListItem term={termFor} mono truncate="middle">
              {name}
            </DescriptionListItem>
          )}
          <DescriptionListItem term={t.filesCached}>
            {ecosystem === "go"
              ? t.filesCachedOf(rows.length, 3)
              : t.filesCachedN(rows.length)}
          </DescriptionListItem>
          <DescriptionListItem term={t.mostRecent}>
            <Time iso={latest || undefined} />
          </DescriptionListItem>
          <DescriptionListItem term={t.totalDownloads}>
            {total.toLocaleString()}
          </DescriptionListItem>
        </DescriptionList>
      </DetailLayoutPanel>
    </DetailLayoutSidebar>
  );
}
