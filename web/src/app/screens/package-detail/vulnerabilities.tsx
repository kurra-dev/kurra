import { useEffect, useMemo, useState } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  SegmentedControl,
  type SegmentedTextOption,
} from "@/components/segmented-control";
import {
  useSeverityMessages,
  type SeverityLevel,
} from "@/components/severity-pill";
import { Tag, TagList } from "@/components/tag";
import { EMPTY_VALUE } from "@/hooks";
import { cn } from "@/lib/utils";

import type {
  AdvisoryDetail,
  ArtifactDetail,
  ArtifactSummary,
  SigningKey,
  VulnerabilityStatus,
} from "../../lib/types-package-detail";
import { EpssFooter } from "../../lib/epss-footer";
import { AdvisoriesTable } from "./advisories-table";
import { LAYER_EVENT, type LayerFilter } from "./advisory-reveal";
import {
  affectsLayer,
  countBySeverity,
  fixablePackages,
} from "./advisory-summary";
import { ImageNotChecked, ImageStaleNote } from "./image-evaluation";
import { imageNotEvaluatedText } from "./image-evaluation-model";
import type { FileDetailsQuery } from "./files-tables";
import { isEcosystem, lastPathSegment } from "./format";
import { KevEntries } from "./kev-entries";
import { usePackageDetailMessages } from "./package-detail.messages";
import {
  DateOnly,
  HashItem,
  RowDownloadButton,
  Section,
  Time,
  Unavailable,
} from "./parts";

/**
 * artifact.vulnerabilities: advisories (npm's own system; cargo, go, maven and nuget through the OSV engine once
 * synced; not_available or not_checked elsewhere, honestly). Each advisory carries an `advisory-<id>` anchor so the
 * advisory check row can point at it. The server's own reason text is English and internal, so the panel says what
 * is known from the status instead.
 */
export function VulnerabilitiesSection({
  vulnerabilities: v,
}: {
  vulnerabilities: VulnerabilityStatus;
}) {
  const t = usePackageDetailMessages();
  if (v.status !== "checked") {
    return (
      <Section title={t.advisoriesPanel}>
        <Unavailable>
          {v.image
            ? imageNotEvaluatedText(v.image, t)
            : v.status === "not_checked"
              ? t.advisoriesNotChecked
              : t.advisoriesNotAvailable}
        </Unavailable>
      </Section>
    );
  }
  const advisories = v.advisories ?? [];
  if (advisories.length === 0) {
    return (
      <Section title={t.advisoriesPanel} flush={!!v.image}>
        {v.image?.state === "stale" ? <ImageStaleNote /> : null}
        <p
          className={cn(
            "m-0 flex flex-wrap items-center gap-2 text-body text-fg-muted",
            v.image && "px-4 py-3",
          )}
        >
          <Badge>{t.advisoriesNone}</Badge>
          <span>
            <Trans
              id="package-detail.advisories.none-as-of"
              comment="Says no advisory is known for this version, and when that was last checked. The placeholder is a relative time, for example 5 minutes ago."
            >
              No known advisories as of <Time iso={v.checked_at} />.
            </Trans>
          </span>
        </p>
        {v.image ? <ImageNotChecked image={v.image} /> : null}
      </Section>
    );
  }
  return <AdvisoriesPanel vulnerabilities={v} advisories={advisories} />;
}

/** Checked advisories: a severity breakdown in the heading that filters the table, and the table. */
function AdvisoriesPanel({
  vulnerabilities: v,
  advisories,
}: {
  vulnerabilities: VulnerabilityStatus;
  advisories: readonly AdvisoryDetail[];
}) {
  const t = usePackageDetailMessages();
  const severity = useSeverityMessages();
  const [level, setLevel] = useState<SeverityLevel | undefined>();
  const [layer, setLayer] = useState<LayerFilter | undefined>();
  useEffect(() => {
    const on = (e: Event) => {
      setLayer((e as CustomEvent<LayerFilter>).detail);
      setLevel(undefined);
    };
    window.addEventListener(LAYER_EVENT, on);
    return () => window.removeEventListener(LAYER_EVENT, on);
  }, []);
  // The severity counts are the layer's when one is picked.
  const inLayer = useMemo(
    () =>
      layer
        ? advisories.filter((a) => affectsLayer(a, layer.digest))
        : advisories,
    [advisories, layer],
  );
  const levels = useMemo(() => countBySeverity(inLayer), [inLayer]);
  const fixable = useMemo(() => fixablePackages(advisories), [advisories]);
  // Shown only with two levels or more, so "All" and at least two others.
  const options: [
    SegmentedTextOption,
    SegmentedTextOption,
    ...SegmentedTextOption[],
  ] = [
    {
      value: "all",
      label: t.advisoriesAllSeverities,
      count: inLayer.length,
    },
    ...levels.map((l) => ({
      value: l.level,
      label: severity.labels[l.level],
      count: l.count,
    })),
  ] as [SegmentedTextOption, SegmentedTextOption, ...SegmentedTextOption[]];
  return (
    <Section
      title={t.advisoriesPanel}
      count={advisories.length}
      id="advisories-panel"
      flush
      actions={
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-small text-fg-muted">
          {fixable ? (
            <span data-slot="advisories-fixable">
              {t.advisoriesFixable(fixable.fixable, fixable.packages)}
            </span>
          ) : null}
          <span>
            <Trans
              id="package-detail.advisories.last-checked"
              comment="Says when advisories were last checked for this version. The placeholder is a relative time, for example 5 minutes ago."
            >
              Last checked <Time iso={v.checked_at} />.
            </Trans>
          </span>
        </span>
      }
    >
      {v.image?.state === "stale" ? <ImageStaleNote /> : null}
      {levels.length > 1 || layer ? (
        <div className="flex flex-wrap items-center gap-2 border-b border-border-default px-4 py-2">
          {levels.length > 1 ? (
            <SegmentedControl
              aria-label={t.advisoriesBySeverity}
              options={options}
              value={level ?? "all"}
              onValueChange={(next) =>
                setLevel(next === "all" ? undefined : (next as SeverityLevel))
              }
            />
          ) : null}
          {layer ? (
            <TagList aria-label={t.advisoriesFilters}>
              <Tag
                variant="filter"
                label={t.advisoriesLayerFilter(layer.step)}
                onRemove={() => setLayer(undefined)}
              />
            </TagList>
          ) : null}
        </div>
      ) : null}
      <AdvisoriesTable
        advisories={advisories}
        level={level}
        layer={layer?.digest}
        onClearLevel={() => setLevel(undefined)}
        onClearLayer={() => setLayer(undefined)}
      />
      {v.image ? <ImageNotChecked image={v.image} /> : null}
      <KevEntries advisories={advisories} />
      <EpssFooter
        epssAsOf={v.epss_as_of}
        epssSyncedAt={v.epss_synced_at}
        osvCheckedAt={v.osv_checked_at}
        kevAsOf={v.kev_as_of}
        kevSyncedAt={v.kev_synced_at}
        className="border-t border-border-default px-4 py-2"
      />
    </Section>
  );
}

function SigningKeyDetails({ signingKey: k }: { signingKey: SigningKey }) {
  const t = usePackageDetailMessages();
  return (
    <DescriptionList>
      {k.name ? (
        <DescriptionListItem term={t.sigKeyName}>{k.name}</DescriptionListItem>
      ) : null}
      {k.email ? (
        <DescriptionListItem term={t.sigKeyEmail}>
          {k.email}
        </DescriptionListItem>
      ) : null}
      <DescriptionListItem term={t.sigKeyId} mono>
        {k.key_id}
      </DescriptionListItem>
      <HashItem
        term={t.sigKeyFingerprint}
        value={k.fingerprint}
        noun={t.sigKeyFingerprintNoun}
      />
      <DescriptionListItem term={t.sigKeyCreated}>
        <DateOnly iso={k.created_at} />
      </DescriptionListItem>
      <DescriptionListItem term={t.sigKeyExpires}>
        {k.expires_at ? <DateOnly iso={k.expires_at} /> : t.sigNever}
      </DescriptionListItem>
    </DescriptionList>
  );
}

/**
 * "Signature verification", not "Attestations". kurra never signs: it verifies. Only a Terraform provider archive
 * has a real check (SHASUMS plus GPG). The cached SHASUMS and signature files are listed with their own checksums
 * and a download.
 */
export function SignatureSection({
  artifact: a,
  ecosystem,
  verificationRows,
  onDownloadRow,
}: {
  artifact: ArtifactDetail;
  ecosystem: string;
  verificationRows?: { row: ArtifactSummary; detail: FileDetailsQuery }[];
  onDownloadRow?: (version: string, path: string, storageKey?: string) => void;
}) {
  const t = usePackageDetailMessages();
  const att = a.attestations;
  const real =
    isEcosystem(ecosystem, "terraform") &&
    att.kind === "terraform_gpg_signature";
  // Nothing to verify: the Trust card carries a single muted row instead of a card of its own.
  if (!real && !(verificationRows && verificationRows.length > 0)) return null;
  return (
    <Section title={t.sigPanel}>
      {real && att.kind === "terraform_gpg_signature" ? (
        <div className="flex flex-col gap-3">
          <p className="m-0 flex flex-wrap items-center gap-2 text-body text-fg-muted">
            <Badge>{t.verified}</Badge>
            <span>
              <Trans
                id="package-detail.signature.verified-at"
                comment="Says the GPG signature of the SHA256SUMS file was verified, and when. SHA256SUMS is a file name. The placeholder is a relative time, for example 5 minutes ago."
              >
                The GPG signature of the SHA256SUMS file was verified{" "}
                <Time iso={att.verified_at} />.
              </Trans>
            </span>
          </p>
          {att.signing_key ? (
            <SigningKeyDetails signingKey={att.signing_key} />
          ) : null}
        </div>
      ) : null}
      {verificationRows && verificationRows.length > 0 ? (
        <ul
          aria-label={t.sigFiles}
          className="m-0 list-none p-0 mt-3 flex flex-col divide-y divide-border-default"
        >
          {verificationRows.map(({ row, detail }) => (
            <li
              key={row.path}
              className="flex flex-wrap items-center justify-between gap-2 py-2 first:pt-0 last:pb-0"
            >
              <div className="min-w-0">
                <div className="text-small text-fg-muted">
                  {lastPathSegment(row.path)}
                </div>
                <div className="text-mono-small break-all">
                  {detail.isLoading
                    ? t.loadingCell
                    : (detail.data?.checksums.sha256 ?? EMPTY_VALUE)}
                </div>
              </div>
              <RowDownloadButton
                file={lastPathSegment(row.path)}
                onClick={() =>
                  onDownloadRow?.(row.version, row.path, row.storage_key)
                }
              />
            </li>
          ))}
        </ul>
      ) : null}
    </Section>
  );
}
