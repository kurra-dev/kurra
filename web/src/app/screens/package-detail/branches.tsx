// The per-ecosystem shapes of the detail body, as the old screen branched: generic (npm, nuget, cargo, PyPI and the
// rest), multi-file (terraform, maven, go) and OCI (docker, helm). Each returns its main-column sections and its
// sidebar; the trust panel is put first by the pane for every shape. An SBOM sits in the sidebar, under the checksums.
import type { ReactNode } from "react";

import type { ArtifactDetail } from "../../lib/types-package-detail";
import { BuildInfoSection } from "./build-info";
import { FilesTable, type FileDetailsQuery } from "./files-tables";
import { isEcosystem, rowVersion } from "./format";
import type { PackageDetailMessages } from "./package-detail.messages";
import { Section } from "./parts";
import { ArtifactFacts, ManifestFacts, VersionSummary } from "./sidebar";
import type { PackageDetailModel } from "./use-package-detail";
import {
  ChartMetadataSection,
  LayersSection,
  SbomSection,
} from "./oci-sections";
import { SignatureSection, VulnerabilitiesSection } from "./vulnerabilities";

export interface Body {
  main: ReactNode;
  sidebar: ReactNode;
}

const pending: FileDetailsQuery = { isLoading: true };

const sourceOf = (m: PackageDetailModel) => ({
  ecosystem: m.ecosystem,
  name: m.name,
  upstream: m.upstream,
  tenantId: m.tenantID,
  version: m.selected
    ? rowVersion(m.ecosystem, m.name, m.selected) || undefined
    : undefined,
});

export interface RowDownload {
  onDownload: (version: string, path: string, storageKey?: string) => void;
  /** The row whose download is in flight. */
  pending?: { version: string; path: string; storageKey?: string };
}

export function genericBody(
  m: PackageDetailModel,
  a: ArtifactDetail | undefined,
  dl: RowDownload,
  t: PackageDetailMessages,
): Body {
  return {
    sidebar: (
      <ArtifactFacts artifact={a} source={sourceOf(m)}>
        {m.isHomebrew ? <SbomSection m={m} /> : null}
      </ArtifactFacts>
    ),
    main: (
      <>
        {filesSection(m, dl, t)}
        {a ? (
          <>
            <VulnerabilitiesSection vulnerabilities={a.vulnerabilities} />
            <SignatureSection artifact={a} ecosystem={m.ecosystem} />
          </>
        ) : null}
      </>
    ),
  };
}

// Every file the selected version has stored, a lone package file included: a checksum or signature file can sit
// beside it. PyPI types and tags its files; every other ecosystem lists them plainly.
function filesSection(
  m: PackageDetailModel,
  dl: RowDownload,
  t: PackageDetailMessages,
): ReactNode {
  const rows = m.isPyPI ? m.pypiGroupRows : m.platformRows;
  if (rows.length === 0) return null;
  return (
    <Section title={t.filesPanel} count={rows.length} flush>
      <FilesTable
        kind={m.isPyPI ? "pypi" : "file"}
        caption={t.filesTableCaption}
        rows={rows}
        pypiRows={m.isPyPI ? m.pypiGroupRows : undefined}
        details={m.multiFileDetails}
        selected={m.selected}
        onSelect={m.applySelection}
        download={dl}
      />
    </Section>
  );
}

export function multiFileBody(
  m: PackageDetailModel,
  a: ArtifactDetail | undefined,
  dl: RowDownload,
  t: PackageDetailMessages,
): Body {
  const isTerraform = isEcosystem(m.ecosystem, "terraform");
  const indexed = m.platformRows.map((row, i) => ({
    row,
    detail: m.multiFileDetails[i] ?? pending,
  }));
  // A cached SHASUMS or signature file shares the version group with the archives but carries no platform: it feeds
  // the signature card, not the platforms table or its count.
  const platforms = isTerraform
    ? indexed.filter((x) => x.row.platform)
    : indexed;
  const verification = isTerraform
    ? indexed.filter((x) => !x.row.platform)
    : [];
  return {
    sidebar: (
      <VersionSummary
        ecosystem={m.ecosystem}
        name={m.name}
        rows={m.platformRows}
        source={sourceOf(m)}
      />
    ),
    main: (
      <>
        <Section
          title={isTerraform ? t.platformsPanel : t.filesPanel}
          count={platforms.length}
          flush
        >
          <FilesTable
            kind={
              isTerraform
                ? "terraform"
                : isEcosystem(m.ecosystem, "go")
                  ? "go"
                  : "maven"
            }
            caption={
              isTerraform ? t.platformsTableCaption : t.filesTableCaption
            }
            rows={platforms.map((x) => x.row)}
            details={platforms.map((x) => x.detail)}
            selected={m.selected}
            onSelect={m.applySelection}
            download={dl}
          />
        </Section>
        {a ? (
          <>
            <VulnerabilitiesSection vulnerabilities={a.vulnerabilities} />
            {isTerraform ? (
              <SignatureSection
                artifact={a}
                ecosystem="terraform"
                verificationRows={verification}
                onDownloadRow={dl.onDownload}
              />
            ) : null}
          </>
        ) : null}
      </>
    ),
  };
}

export function ociBody(
  m: PackageDetailModel,
  a: ArtifactDetail | undefined,
  dl: RowDownload,
  t: PackageDetailMessages,
): Body {
  if (!m.manifestDigest) {
    // A blob row selected directly, with no manifest or tag above it (a hosted chart's archive): the generic shape.
    return {
      sidebar: <ArtifactFacts artifact={a} source={sourceOf(m)} />,
      main: (
        <>
          {filesSection(m, dl, t)}
          {a ? (
            <>
              <VulnerabilitiesSection vulnerabilities={a.vulnerabilities} />
              <SignatureSection artifact={a} ecosystem={m.ecosystem} />
            </>
          ) : null}
        </>
      ),
    };
  }
  return {
    sidebar: (
      <ManifestFacts
        digest={m.manifestDigest}
        sizeBytes={m.imageSizeBytes}
        artifact={a}
        tag={m.currentTag}
        source={sourceOf(m)}
      >
        <SbomSection m={m} />
      </ManifestFacts>
    ),
    main: (
      <>
        {!a ? (
          <p className="m-0 text-small text-fg-muted">{t.tagPulledNote}</p>
        ) : null}
        <LayersSection m={m} />
        {m.isHelmChart ? (
          <ChartMetadataSection m={m} />
        ) : (
          <BuildInfoSection m={m} />
        )}
        {a ? (
          <>
            <VulnerabilitiesSection vulnerabilities={a.vulnerabilities} />
            <SignatureSection artifact={a} ecosystem={m.ecosystem} />
          </>
        ) : null}
      </>
    ),
  };
}
