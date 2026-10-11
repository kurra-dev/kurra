import type { ReactNode } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";
import { Table, type TableColumn } from "@/components/table";
import { toast } from "@/components/toast";
import { EMPTY_VALUE } from "@/hooks";

import {
  useDownloadSBOM,
  useRetrySBOM,
} from "../../lib/queries/package-detail";
import type { OCIManifestEntry } from "../../lib/types-package-detail";
import { FLUSH_TABLE } from "./flush-table";
import { formatBytes } from "./format";
import {
  PRICING_HREF,
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { HashCell, Section, Time, Unavailable } from "./parts";
import type { PackageDetailModel } from "./use-package-detail";

interface LayerRow {
  id: string;
  entry: OCIManifestEntry;
  createdBy?: string;
}

const rowId = (e: OCIManifestEntry) => `${e.role}-${e.position}`;

const roleLabel = (
  e: OCIManifestEntry,
  helm: boolean,
  t: PackageDetailMessages,
) =>
  e.role === "manifest"
    ? e.platform || t.manifestFallback
    : helm
      ? t.chartRole(e.role)
      : t.ociRole(e.role);

// The lowercase noun that names a row's digest on its copy button.
const digestNoun = (
  e: OCIManifestEntry,
  helm: boolean,
  t: PackageDetailMessages,
) =>
  e.role === "manifest"
    ? t.digestOfManifest(e.platform || t.manifestFallback)
    : helm
      ? t.digestOfChartPart(t.chartRole(e.role))
      : e.role === "config"
        ? t.digestOfConfig
        : t.digestOfLayer(e.position);

function columns(
  helm: boolean,
  t: PackageDetailMessages,
): readonly TableColumn<LayerRow>[] {
  return [
    {
      id: "role",
      header: helm ? t.colChartPart : t.colLayerRole,
      identity: true,
      priority: 1,
      sortable: true,
      sortValue: (r) => roleLabel(r.entry, helm, t),
      cell: (r) => roleLabel(r.entry, helm, t),
    },
    helm
      ? {
          id: "media",
          header: t.colMediaType,
          priority: 2,
          mono: true,
          truncate: "middle",
          sortable: true,
          sortValue: (r) => r.entry.media_type,
          cell: (r) => r.entry.media_type,
        }
      : {
          id: "digest",
          header: t.colDigest,
          priority: 2,
          sortable: true,
          sortValue: (r) => r.entry.digest,
          cell: (r) => (
            <HashCell
              value={r.entry.digest}
              noun={digestNoun(r.entry, false, t)}
            />
          ),
        },
    {
      id: "size",
      header: t.colSize,
      priority: 1,
      kind: "numeric",
      sortable: true,
      sortValue: (r) => r.entry.size_bytes,
      cell: (r) => formatBytes(r.entry.size_bytes),
    },
    ...(helm
      ? []
      : ([
          {
            id: "created",
            header: t.colCreatedBy,
            priority: 3,
            mono: true,
            truncate: "end",
            sortable: true,
            sortValue: (r: LayerRow) => r.createdBy ?? null,
            cell: (r: LayerRow) => r.createdBy ?? EMPTY_VALUE,
          },
          {
            id: "vulns",
            header: t.colAdvisories,
            priority: 3,
            // Every row reads "not checked" until layer scanning exists, so the order stays as given.
            sortable: true,
            sortValue: () => t.layerAdvisoriesNotChecked,
            cell: () => (
              <span className="text-fg-muted">
                {t.layerAdvisoriesNotChecked}
              </span>
            ),
          },
        ] as const)),
  ];
}

function ChildEntries({
  entries,
  loading,
  platform,
  helm,
  history,
}: {
  entries: OCIManifestEntry[];
  loading: boolean;
  platform: string;
  helm: boolean;
  history: Map<number, string>;
}) {
  const t = usePackageDetailMessages();
  if (loading) {
    return (
      <p className="m-0 text-small text-fg-muted">{t.childLoading(platform)}</p>
    );
  }
  if (entries.length === 0) {
    return <p className="m-0 text-small text-fg-muted">{t.childNotRecorded}</p>;
  }
  return (
    <ul className="m-0 list-none p-0 flex flex-col divide-y divide-border-default">
      {entries.map((e) => (
        <li
          key={rowId(e)}
          className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2 text-small"
        >
          <span className="w-16 text-fg-muted">
            {helm ? t.chartRole(e.role) : t.ociRole(e.role)}
          </span>
          <HashCell
            value={e.digest}
            noun={
              e.role === "config"
                ? t.childDigestOfConfig(platform)
                : e.role === "layer"
                  ? t.childDigestOfLayer(platform, e.position)
                  : t.childDigestOfManifest(platform, e.position)
            }
          />
          <span>{formatBytes(e.size_bytes)}</span>
          {!helm && e.role === "layer" ? (
            <span className="min-w-0 flex-1 truncate text-mono-small text-fg-muted">
              {history.get(e.position) ?? EMPTY_VALUE}
            </span>
          ) : null}
        </li>
      ))}
    </ul>
  );
}

/** A manifest's config, layers (or a multi-arch index's child manifests, each expandable). */
export function LayersSection({ m }: { m: PackageDetailModel }) {
  const t = usePackageDetailMessages();
  const helm = m.isHelmChart;
  const entries = m.manifestEntries;
  const isIndex =
    entries.length > 0 && entries.every((e) => e.role === "manifest");
  const rows: LayerRow[] = entries.map((e) => ({
    id: rowId(e),
    entry: e,
    createdBy: e.role === "layer" ? m.layerHistory.get(e.position) : undefined,
  }));
  const title = helm ? t.chartContentsPanel : t.layersPanel;
  return (
    <Section title={title} flush={entries.length > 0}>
      {entries.length === 0 ? (
        <div className="p-4">
          <Unavailable>{t.manifestNotRecorded}</Unavailable>
        </div>
      ) : (
        <Table<LayerRow>
          stickyHeader={false}
          clientSort
          className={FLUSH_TABLE}
          caption={title}
          columns={columns(helm, t)}
          rows={rows}
          getRowLabel={(r) => roleLabel(r.entry, helm, t)}
          {...(isIndex
            ? {
                expanded: rows
                  .filter((r) => r.entry.digest === m.expandedChild)
                  .map((r) => r.id),
                onExpandedChange: (ids: readonly string[]) => {
                  const fresh = rows.find(
                    (r) =>
                      ids.includes(r.id) && r.entry.digest !== m.expandedChild,
                  );
                  m.setExpandedChild(fresh ? fresh.entry.digest : null);
                },
                renderDetail: (r: LayerRow): ReactNode => (
                  <ChildEntries
                    entries={m.childEntries}
                    loading={m.childManifest.isLoading}
                    platform={roleLabel(r.entry, helm, t)}
                    helm={m.childIsHelmChart}
                    history={m.childLayerHistory}
                  />
                ),
              }
            : {})}
        />
      )}
    </Section>
  );
}

/** Chart.yaml-derived fields, parsed off the config layer the first time kurra fetched it. */
export function ChartMetadataSection({ m }: { m: PackageDetailModel }) {
  const t = usePackageDetailMessages();
  const q = m.chartMetadata;
  const c = q.data?.found ? q.data.data : undefined;
  return (
    <Section
      title={t.chartMetadataPanel}
      status={q.isLoading ? "loading" : "ready"}
    >
      {c ? (
        <DescriptionList>
          <DescriptionListItem term={t.chartVersion} mono>
            {c.version}
          </DescriptionListItem>
          <DescriptionListItem term={t.appVersion} mono>
            {c.app_version}
          </DescriptionListItem>
          {c.description ? (
            <DescriptionListItem term={t.description}>
              {c.description}
            </DescriptionListItem>
          ) : null}
          {c.dependencies.length > 0 ? (
            <DescriptionListItem term={t.dependencies} mono>
              {c.dependencies
                .map((d) => (d.version ? `${d.name} ${d.version}` : d.name))
                .join(", ")}
            </DescriptionListItem>
          ) : null}
          {c.maintainers.length > 0 ? (
            <DescriptionListItem term={t.maintainers}>
              {c.maintainers.map((x) => x.email || x.name).join(", ")}
            </DescriptionListItem>
          ) : null}
        </DescriptionList>
      ) : (
        <Unavailable>{t.chartNotParsed}</Unavailable>
      )}
    </Section>
  );
}

/** Enterprise: an automatically generated CycloneDX SBOM for the manifest, downloadable when ready. */
export function SbomSection({ m }: { m: PackageDetailModel }) {
  const t = usePackageDetailMessages();
  const download = useDownloadSBOM(m.tenantID);
  const retry = useRetrySBOM(m.tenantID);
  const unlocked = m.entitled("sbom");
  const s = m.sbomStatus;
  const locked =
    !m.entitlements.isLoading && !unlocked
      ? {
          feature: t.sbomLocked,
          action: (
            <Link href={PRICING_HREF} external>
              {t.viewPlans}
            </Link>
          ),
        }
      : undefined;

  const onDownload = () =>
    download.mutate(m.sbomFilter, {
      onSuccess: (result) => {
        if (result.status === "ok") {
          window.open(result.url, "_blank", "noopener,noreferrer");
        } else {
          toast.error(t.downloadUnavailable);
        }
      },
      onError: () => toast.error(t.downloadFailed),
    });
  const onRetry = () =>
    retry.mutate(m.sbomFilter, {
      onSuccess: () => toast.success(t.sbomRetried),
      onError: () => toast.error(t.sbomRetryFailed),
    });

  let body: ReactNode;
  const d = s.data;
  if (d?.status === "ready") {
    body = (
      <div className="flex flex-wrap items-center gap-3">
        <Badge>{t.sbomReady}</Badge>
        <span className="text-body text-fg-muted">
          {d.format}
          {d.size_bytes ? ` · ${formatBytes(d.size_bytes)}` : ""}
          {d.generated_at ? (
            <>
              {" · "}
              <Time iso={d.generated_at} />
            </>
          ) : null}
        </span>
        <Button loading={download.isPending} onClick={onDownload}>
          {t.sbomDownload}
        </Button>
      </div>
    );
  } else if (d?.status === "failed") {
    // Only a person who can retry gets the button. Anyone else is told who can.
    body = m.canRetrySBOM ? (
      <div className="flex flex-wrap items-center gap-3">
        <Badge>{t.sbomFailed}</Badge>
        {d.error ? (
          <span className="text-body text-fg-muted">{d.error}</span>
        ) : null}
        <Button loading={retry.isPending} onClick={onRetry}>
          {t.sbomRetry}
        </Button>
      </div>
    ) : (
      <Unavailable>{t.sbomFailedNoRetry}</Unavailable>
    );
  } else if (d?.status === "pending") {
    body = <p className="m-0 text-body text-fg-muted">{t.sbomGenerating}</p>;
  } else {
    body = <Unavailable>{t.sbomNone}</Unavailable>;
  }

  return (
    <Section
      title={t.sbomPanel}
      description={t.sbomDescription}
      locked={locked}
      status={
        m.entitlements.isLoading || (unlocked && s.isLoading)
          ? "loading"
          : "ready"
      }
    >
      {body}
    </Section>
  );
}
