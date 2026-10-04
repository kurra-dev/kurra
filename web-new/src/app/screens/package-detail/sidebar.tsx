import { useMemo } from "react";

import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { DetailLayoutSidebar } from "@/components/detail-layout";
import { formatNumber } from "@/lib/i18n";

import type {
  ArtifactDetail,
  ArtifactSummary,
  OCIImageTag,
} from "../../lib/types-package-detail";
import { displayPath, formatBytes } from "./format";
import { packageDetailMessages as t } from "./package-detail.messages";
import { FactItem, HashItem, Section, Time } from "./parts";
import type { ArtifactUpstream } from "../../lib/types-package-detail";
import { UpstreamFact } from "./upstream-links";

export interface UpstreamProps {
  ecosystem: string;
  name: string;
  upstream?: ArtifactUpstream;
  tenantId: string;
  version?: string;
}

const SIDEBAR_NAME = "Package details";

/** The facts of the selected row: when it was cached, its size and identity, its checksums. */
export function ArtifactFacts({
  artifact: a,
  ready = true,
  source,
}: {
  artifact?: ArtifactDetail;
  ready?: boolean;
  source: UpstreamProps;
}) {
  const status = ready ? "ready" : "loading";
  return (
    <DetailLayoutSidebar aria-label={SIDEBAR_NAME}>
      <Section facts title={t.cachedPanel} status={status}>
        <DescriptionList>
          <DescriptionListItem term={t.cachedAt}>
            <Time iso={a?.cached_at} />
          </DescriptionListItem>
          <DescriptionListItem term={t.lastAccessed}>
            <Time iso={a?.last_accessed_at} />
          </DescriptionListItem>
          <DescriptionListItem term={t.pulls}>
            {a ? formatNumber(a.download_count) : undefined}
          </DescriptionListItem>
          <UpstreamFact {...source} ready={ready && !!a} />
        </DescriptionList>
      </Section>
      <Section facts title={t.sizePanel} status={status}>
        <DescriptionList>
          {a?.path ? (
            <FactItem
              term={t.path}
              value={displayPath(a.path)}
              noun={t.path}
              copyValue={a.path}
              tail={24}
            />
          ) : (
            <DescriptionListItem term={t.path} mono>
              {t.noPath}
            </DescriptionListItem>
          )}
          <DescriptionListItem term={t.size}>
            {a ? formatBytes(a.size_bytes) : undefined}
          </DescriptionListItem>
          {a?.platform ? (
            <DescriptionListItem term={t.platform} mono>
              {a.platform}
            </DescriptionListItem>
          ) : null}
        </DescriptionList>
      </Section>
      <Section facts title={t.checksumsPanel} status={status}>
        <DescriptionList>
          <HashItem
            term={t.sha256}
            value={a?.checksums.sha256}
            noun={t.sha256}
          />
          <HashItem term={t.sha1} value={a?.checksums.sha1} noun={t.sha1} />
          <HashItem term={t.sri} value={a?.checksums.sri} noun={t.sri} />
        </DescriptionList>
      </Section>
    </DetailLayoutSidebar>
  );
}

/** A container image or chart: identity is the manifest digest; size comes from its own layers. */
export function ManifestFacts({
  digest,
  sizeBytes,
  artifact: a,
  tag,
  source,
}: {
  digest: string;
  sizeBytes: number;
  artifact?: ArtifactDetail;
  tag?: OCIImageTag;
  source: UpstreamProps;
}) {
  return (
    <DetailLayoutSidebar aria-label={SIDEBAR_NAME}>
      <Section facts title={t.cachedPanel}>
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
                {formatNumber(a.download_count)}
              </DescriptionListItem>
            </>
          ) : (
            <>
              <DescriptionListItem term={t.resolved}>
                <Time iso={tag?.resolved_at} />
              </DescriptionListItem>
              <FactItem term={t.mediaType} value={tag?.media_type} tail={16} />
            </>
          )}
          <UpstreamFact {...source} />
        </DescriptionList>
      </Section>
      <Section facts title={t.sizePanel}>
        <DescriptionList>
          <FactItem
            term={t.manifestDigest}
            value={digest}
            noun={t.manifestDigest}
          />
          {sizeBytes > 0 ? (
            <DescriptionListItem term={t.compressedSize}>
              {formatBytes(sizeBytes)}
            </DescriptionListItem>
          ) : null}
        </DescriptionList>
      </Section>
      {a ? (
        <Section facts title={t.checksumsPanel}>
          <DescriptionList>
            <HashItem
              term={t.sha256}
              value={a.checksums.sha256}
              noun={t.sha256}
            />
          </DescriptionList>
        </Section>
      ) : null}
    </DetailLayoutSidebar>
  );
}

/** The rollup every multi-file ecosystem's table sits beside. */
export function VersionSummary({
  ecosystem,
  name,
  rows,
  source,
}: {
  ecosystem: string;
  name: string;
  rows: ArtifactSummary[];
  source: UpstreamProps;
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
      <Section facts title={t.summaryPanel}>
        <DescriptionList>
          {ecosystem === "terraform" ? (
            <DescriptionListItem term={termFor}>
              {name.split("/")[0]}
            </DescriptionListItem>
          ) : (
            <FactItem term={termFor} value={name} tail={16} />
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
            {formatNumber(total)}
          </DescriptionListItem>
          <UpstreamFact {...source} />
        </DescriptionList>
      </Section>
    </DetailLayoutSidebar>
  );
}
