// The per-ecosystem shapes of the detail body, as the old screen branched: generic (npm, nuget, cargo, PyPI and the
// rest), multi-file (terraform, maven, go) and OCI (docker, helm). Each returns its main-column sections and its
// sidebar; the trust panel is appended by the pane for every shape.
import type { ReactNode } from "react";

import type { ArtifactDetail } from "../../lib/types-package-detail";
import { FilesTable, type FileDetailsQuery } from "./files-tables";
import { rowVersion } from "./format";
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
    sidebar: <ArtifactFacts artifact={a} source={sourceOf(m)} />,
    main: (
      <>
        {m.isPyPI ? (
          <Section title={t.filesPanel} count={m.pypiGroupRows.length} flush>
            <FilesTable
              kind="pypi"
              caption={t.filesTableCaption}
              rows={m.pypiGroupRows}
              pypiRows={m.pypiGroupRows}
              details={m.multiFileDetails}
              selected={m.selected}
              onSelect={m.applySelection}
              download={dl}
            />
          </Section>
        ) : null}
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

export function multiFileBody(
  m: PackageDetailModel,
  a: ArtifactDetail | undefined,
  dl: RowDownload,
  t: PackageDetailMessages,
): Body {
  const isTerraform = m.ecosystem === "terraform";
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
              isTerraform ? "terraform" : m.ecosystem === "go" ? "go" : "maven"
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
  t: PackageDetailMessages,
): Body {
  if (!m.manifestDigest) {
    // A blob row selected directly, with no manifest or tag above it: the generic metadata shape.
    return {
      sidebar: <ArtifactFacts artifact={a} source={sourceOf(m)} />,
      main: a ? (
        <>
          <VulnerabilitiesSection vulnerabilities={a.vulnerabilities} />
          <SignatureSection artifact={a} ecosystem={m.ecosystem} />
        </>
      ) : null,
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
      />
    ),
    main: (
      <>
        {!a ? (
          <p className="m-0 text-small text-fg-muted">{t.tagPulledNote}</p>
        ) : null}
        <LayersSection m={m} />
        {m.isHelmChart ? <ChartMetadataSection m={m} /> : null}
        <SbomSection m={m} />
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
