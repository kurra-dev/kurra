import type { ReactNode } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { CodeBlock } from "@/components/code-block";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";
import { Table, type TableColumn } from "@/components/table";
import { toast } from "@/components/toast";
import { EMPTY_VALUE } from "@/hooks";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useDownloadSBOM,
  useRetrySBOM,
} from "../../lib/queries/package-detail";
import type {
  OCIManifestEntry,
  VulnerabilityStatus,
} from "../../lib/types-package-detail";
import { showLayerAdvisories } from "./advisory-reveal";
import {
  advisoriesByLayer,
  COUNTED_LEVELS,
  otherCount,
} from "./advisory-summary";
import { FLUSH_TABLE } from "./flush-table";
import {
  formatBytes,
  formatInstruction,
  imageSteps,
  type ImageStep,
} from "./format";
import {
  PRICING_HREF,
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { Section, Time, Unavailable } from "./parts";
import { SeverityCounts } from "./severity-counts";
import type { PackageDetailModel } from "./use-package-detail";

interface ChartPartRow {
  id: string;
  entry: OCIManifestEntry;
}

interface StepRow extends ImageStep {
  n: number;
}

function chartColumns(
  t: PackageDetailMessages,
): readonly TableColumn<ChartPartRow>[] {
  return [
    {
      id: "role",
      header: t.colChartPart,
      identity: true,
      priority: 1,
      sortable: true,
      sortValue: (r) => t.chartRole(r.entry.role),
      cell: (r) => t.chartRole(r.entry.role),
    },
    {
      id: "media",
      header: t.colMediaType,
      priority: 2,
      mono: true,
      truncate: "middle",
      sortable: true,
      sortValue: (r) => r.entry.media_type,
      cell: (r) => r.entry.media_type,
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
  ];
}

// An image reads as its Dockerfile: one row per instruction, with the layer (and its size) the instruction produced.
function stepColumns(
  t: PackageDetailMessages,
  vulnerabilities: VulnerabilityStatus | undefined,
): readonly TableColumn<StepRow>[] {
  const checked = vulnerabilities?.status === "checked";
  // An image whose SBOM did not record layers has advisories for the whole image only.
  const byLayer = checked
    ? advisoriesByLayer(vulnerabilities.advisories ?? [])
    : undefined;
  const wholeImage = checked
    ? t.layerAdvisoriesImageWide
    : t.layerAdvisoriesNotChecked;
  const advisories: TableColumn<StepRow> = byLayer
    ? {
        id: "vulns",
        header: t.colAdvisories,
        priority: 3,
        width: 200,
        sortable: true,
        // Most severe first: by critical count, then high, moderate, low and the rest.
        sortValue: (r) => {
          if (!r.layer) return null;
          const c = byLayer.get(r.layer.digest);
          const counts = [
            ...COUNTED_LEVELS.map((l) => c?.byLevel[l] ?? 0),
            c ? otherCount(c) : 0,
          ];
          return counts.reduce((v, n) => v * 1e3 + Math.min(n, 999), 0);
        },
        cell: (r) => {
          if (!r.layer) return EMPTY_VALUE;
          const counts = byLayer.get(r.layer.digest);
          if (!counts) {
            // Nothing to show in the Advisories panel, so not a link.
            return (
              <span>
                <SeverityCounts
                  counts={{ total: 0, byLevel: {} }}
                  otherLabel={t.layerAdvisoriesOther}
                />
                <span className="sr-only">{t.layerAdvisoriesNone}</span>
              </span>
            );
          }
          const digest = r.layer.digest;
          return (
            <Link
              href="#advisories-panel"
              variant="muted"
              aria-label={t.layerAdvisoriesShow(r.n, {
                critical: counts.byLevel.critical ?? 0,
                high: counts.byLevel.high ?? 0,
                moderate: counts.byLevel.moderate ?? 0,
                low: counts.byLevel.low ?? 0,
                other: otherCount(counts),
              })}
              onClick={(e) => {
                e.preventDefault();
                showLayerAdvisories({ digest, step: r.n });
              }}
            >
              <SeverityCounts
                counts={counts}
                otherLabel={t.layerAdvisoriesOther}
              />
            </Link>
          );
        },
      }
    : {
        id: "vulns",
        header: t.colAdvisories,
        priority: 3,
        width: 112,
        // Every layer reads the same, so the order stays as given.
        sortable: true,
        sortValue: (r) => (r.layer ? wholeImage : null),
        cell: (r) =>
          r.layer ? (
            <span className="text-fg-muted">{wholeImage}</span>
          ) : (
            EMPTY_VALUE
          ),
      };
  return [
    {
      id: "step",
      header: t.colStep,
      priority: 1,
      width: 64,
      kind: "numeric",
      sortable: true,
      sortValue: (r) => r.n,
      cell: (r) => r.n,
    },
    {
      id: "instruction",
      header: t.colInstruction,
      identity: true,
      priority: 1,
      mono: true,
      truncate: "end",
      sortable: true,
      sortValue: (r) => r.command ?? null,
      cell: (r) => r.command ?? EMPTY_VALUE,
    },
    {
      id: "size",
      header: t.colSize,
      priority: 1,
      width: 104,
      kind: "numeric",
      sortable: true,
      sortValue: (r) => r.layer?.size_bytes ?? null,
      cell: (r) => (r.layer ? formatBytes(r.layer.size_bytes) : EMPTY_VALUE),
    },
    advisories,
  ];
}

/** A chart's parts, or an image's Dockerfile steps (the picked platform's, for a multi-arch index). */
export function LayersSection({ m }: { m: PackageDetailModel }) {
  const t = usePackageDetailMessages();
  const helm = m.isHelmChart;
  const title = helm ? t.chartContentsPanel : t.layersPanel;
  const steps: StepRow[] = imageSteps(m.imageEntries, m.imageHistory).map(
    (s, i) => ({ ...s, n: i + 1 }),
  );
  const empty = helm ? m.manifestEntries.length === 0 : steps.length === 0;
  return (
    <Section title={title} flush={!empty}>
      {empty ? (
        <div className="p-4">
          <Unavailable>
            {m.imageLoading
              ? t.layersLoading
              : m.isImageIndex
                ? t.childNotRecorded
                : t.manifestNotRecorded}
          </Unavailable>
        </div>
      ) : helm ? (
        <Table<ChartPartRow>
          stickyHeader={false}
          clientSort
          className={FLUSH_TABLE}
          caption={title}
          columns={chartColumns(t)}
          rows={m.manifestEntries.map((entry) => ({
            id: `${entry.role}-${entry.position}`,
            entry,
          }))}
          getRowLabel={(r) => t.chartRole(r.entry.role)}
        />
      ) : (
        <Table<StepRow>
          stickyHeader={false}
          clientSort
          className={FLUSH_TABLE}
          caption={title}
          columns={stepColumns(t, m.artifact.data?.vulnerabilities)}
          rows={steps}
          getRowLabel={(r) => t.stepLabel(r.n)}
          detailToggle="always"
          canExpand={(r) => r.command !== undefined}
          renderDetail={(r) => (
            <CodeBlock
              label={t.stepLabel(r.n)}
              code={r.command === undefined ? "" : formatInstruction(r.command)}
              language="docker"
              lineNumbers="off"
              defaultWrap
            />
          )}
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

/** Enterprise: the manifest's generated CycloneDX SBOM, or a homebrew bottle's embedded SPDX one, downloadable when ready. */
export function SbomSection({ m }: { m: PackageDetailModel }) {
  const t = usePackageDetailMessages();
  const apiError = useApiErrorCopy();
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
      onError: (e) => toast.error(t.downloadFailed(apiError(e).reason)),
    });
  const onRetry = () =>
    retry.mutate(m.sbomFilter, {
      onSuccess: () => toast.success(t.sbomRetried),
      onError: () => toast.error(t.sbomRetryFailed),
    });
  const onRegenerate = () =>
    retry.mutate(m.sbomFilter, {
      onSuccess: () => toast.success(t.sbomRegenerated),
      onError: () => toast.error(t.sbomRegenerateFailed),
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
        {/* A bottle's SBOM is the one it carries, so only a generated one can be made again. */}
        {m.canRetrySBOM && !m.isHomebrew ? (
          <Button
            variant="ghost"
            loading={retry.isPending}
            onClick={onRegenerate}
          >
            {t.sbomRegenerate}
          </Button>
        ) : null}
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
  } else if (d?.status === "absent") {
    // Nothing a retry can change: the bottle's bytes are fixed by its digest.
    body = (
      <Unavailable>
        {t.sbomAbsent}
        {d.error ? ` ${d.error}` : ""}
      </Unavailable>
    );
  } else if (d?.status === "pending") {
    body = (
      <p className="m-0 text-body text-fg-muted">
        {m.isHomebrew ? t.sbomReadingBottle : t.sbomGenerating}
      </p>
    );
  } else {
    body = (
      <Unavailable>{m.isHomebrew ? t.sbomNoneBottle : t.sbomNone}</Unavailable>
    );
  }

  return (
    <Section
      title={t.sbomPanel}
      description={m.isHomebrew ? t.sbomDescriptionBottle : t.sbomDescription}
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
