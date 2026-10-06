// All of the pane's queries and derived selection state, in one place so the section components stay presentational.
// The logic is the old screen's (web/src/screens/package-detail/index.tsx), reorganized.
import { useEffect, useMemo, useState } from "react";

import { useAuth } from "../../lib/auth";
import {
  useAdvisoryQuarantineVerdicts,
  useArtifact,
  useArtifactDetails,
  useEntitlements,
  useOCIChartMetadata,
  useOCIImageHistory,
  useOCIImageTags,
  useOCIManifest,
  usePackageVersions,
  useSBOMStatus,
} from "../../lib/queries/package-detail";
import type {
  ArtifactSummary,
  DetailEntitlements,
} from "../../lib/types-package-detail";
import {
  groupKey,
  imageSize,
  isHelmChartManifest,
  lastPathSegment,
  layerHistoryByPosition,
  manifestDigestOf,
  manifestPathPrefix,
  MULTI_FILE_ECOSYSTEMS,
  OCI_ECOSYSTEMS,
  parsePyPIFilename,
  rowsForVersion,
} from "./format";

export interface PackageDetailInput {
  ecosystem: string;
  name: string;
  version?: string;
  path?: string;
  onVersionChange?: (version: string, path: string) => void;
}

export type Selection = { version: string; path: string };

export type PyPIRow = ArtifactSummary & {
  parsed: { version: string; type: "sdist" | "wheel" | "other"; tag: string };
};

/** Group key for PyPI files whose version can't be read from the file name. Never shown: the label is a message. */
export const UNKNOWN_PYPI = "(unknown)";

export function usePackageDetail(input: PackageDetailInput) {
  const { ecosystem, name, onVersionChange } = input;
  const { me } = useAuth();
  const tenantID = me.tenant.id;

  const versions = usePackageVersions(tenantID, { ecosystem, name });
  const versionList = useMemo(
    () => versions.data?.pages.flatMap((page) => page.data) ?? [],
    [versions.data],
  );

  // The tag a docker/helm image was actually pulled by: the real "version" of an image, most recent first.
  const tags = useOCIImageTags(tenantID, { ecosystem, name });
  const tagList = useMemo(() => tags.data?.data ?? [], [tags.data]);
  const usingTags = tagList.length > 0;

  const [selected, setSelected] = useState<Selection | undefined>(
    input.version !== undefined || input.path !== undefined
      ? { version: input.version ?? "", path: input.path ?? "" }
      : undefined,
  );

  function applySelection(version: string, path: string) {
    setSelected({ version, path });
    onVersionChange?.(version, path);
  }

  // Default to the newest tag once known, else the newest cached row, unless the URL already named one.
  useEffect(() => {
    if (selected) return;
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

  // Back/Forward changed the URL's selection under us: follow it.
  useEffect(() => {
    if (input.version === undefined && input.path === undefined) return;
    const next = { version: input.version ?? "", path: input.path ?? "" };
    setSelected((cur) =>
      cur && cur.version === next.version && cur.path === next.path
        ? cur
        : next,
    );
  }, [input.version, input.path]);

  const manifestDigest = manifestDigestOf(selected?.path);
  const currentTag = tagList.find((t) => t.manifest_digest === manifestDigest);

  const isOCI = OCI_ECOSYSTEMS.has(ecosystem);
  const isMultiFile = MULTI_FILE_ECOSYSTEMS.has(ecosystem);
  const isPyPI = ecosystem === "pypi";
  const isNpm = ecosystem === "npm";
  const isNpmPublished = ecosystem === "npm-published";

  const platformRows = selected
    ? rowsForVersion(versionList, groupKey(selected))
    : [];

  // PyPI groups are rebuilt from filenames of the raw list (groupKey's path fallback is the bug being routed around).
  const pypiRows: PyPIRow[] = useMemo(
    () =>
      isPyPI
        ? versionList.map((v) => ({
            ...v,
            parsed: parsePyPIFilename(name, lastPathSegment(v.path)),
          }))
        : [],
    [isPyPI, versionList, name],
  );
  const pypiVersions = useMemo(
    () =>
      Array.from(
        new Set(pypiRows.map((r) => r.parsed.version || UNKNOWN_PYPI)),
      ),
    [pypiRows],
  );
  const selectedPyPIVersion = selected
    ? pypiRows.find((r) => r.path === selected.path)?.parsed.version ||
      UNKNOWN_PYPI
    : "";
  const pypiGroupRows = pypiRows.filter(
    (r) => (r.parsed.version || UNKNOWN_PYPI) === selectedPyPIVersion,
  );

  // Rows needing their own ArtifactDetail (checksums): the multi-file tables, or PyPI's reconstructed group.
  const multiFileRows = isMultiFile
    ? platformRows
    : isPyPI
      ? pypiGroupRows
      : [];
  const multiFileDetails = useArtifactDetails(
    tenantID,
    ecosystem,
    name,
    multiFileRows.map((r) => ({ version: r.version, path: r.path })),
  );

  const artifact = useArtifact(
    tenantID,
    { ecosystem, name, version: selected?.version, path: selected?.path },
    Boolean(selected),
  );

  // The detail's upstream, else any cached row's (a tag-only image has no detail).
  const upstream =
    artifact.data?.upstream ?? versionList.find((v) => v.upstream)?.upstream;

  const manifest = useOCIManifest(
    tenantID,
    { ecosystem, name, digest: manifestDigest },
    Boolean(manifestDigest),
  );
  const manifestEntries = useMemo(
    () => manifest.data?.data ?? [],
    [manifest.data],
  );
  const configDigest =
    manifestEntries.find((e) => e.role === "config")?.digest ?? "";
  // A registry such as ghcr.io serves images and charts under one host: the config media type is the signal.
  const isHelmChart = isHelmChartManifest(manifestEntries);
  const displayEcosystem = isHelmChart ? "helm" : ecosystem;
  const history = useOCIImageHistory(
    tenantID,
    { ecosystem, name, config_digest: configDigest },
    Boolean(configDigest) && !isHelmChart,
  );
  const chartMetadata = useOCIChartMetadata(
    tenantID,
    { ecosystem, name, config_digest: configDigest },
    Boolean(configDigest) && isHelmChart,
  );

  // A multi-arch index's rows are child manifests: expanding one fetches that child's own structure and history.
  const [expandedChild, setExpandedChild] = useState<string | null>(null);
  useEffect(() => {
    setExpandedChild(null);
  }, [manifestDigest]);
  const childManifest = useOCIManifest(
    tenantID,
    { ecosystem, name, digest: expandedChild ?? "" },
    Boolean(expandedChild),
  );
  const childEntries = useMemo(
    () => childManifest.data?.data ?? [],
    [childManifest.data],
  );
  const childConfigDigest =
    childEntries.find((e) => e.role === "config")?.digest ?? "";
  const childIsHelmChart = isHelmChartManifest(childEntries);
  const childHistory = useOCIImageHistory(
    tenantID,
    { ecosystem, name, config_digest: childConfigDigest },
    Boolean(childConfigDigest) && !childIsHelmChart,
  );

  // An SBOM covers the whole image or chart: keyed by the manifest digest.
  const sbomFilter = { ecosystem, name, digest: manifestDigest };
  const sbomStatus = useSBOMStatus(
    tenantID,
    sbomFilter,
    Boolean(manifestDigest),
  );

  const entitlements = useEntitlements(me.organization.id);
  // A plan this caller can't read (null, no organization role) locks nothing: the server decides.
  const entitled = (flag: keyof DetailEntitlements) =>
    entitlements.data === null || entitlements.data?.[flag] === true;
  // advisoryquarantine only has an opinion at npm's version grain; the route 404s harmlessly on OSS.
  const advisoryVerdicts = useAdvisoryQuarantineVerdicts(tenantID, isNpm);
  const advisoryVerdict = advisoryVerdicts.data?.find(
    (v) => v.name === name && v.version === selected?.version,
  );

  return {
    ecosystem,
    name,
    tenantID,
    me,
    versions,
    versionList,
    tags,
    tagList,
    usingTags,
    selected,
    applySelection,
    manifestDigest,
    currentTag,
    isOCI,
    isMultiFile,
    isPyPI,
    isNpm,
    isNpmPublished,
    platformRows,
    pypiRows,
    pypiVersions,
    selectedPyPIVersion,
    pypiGroupRows,
    multiFileDetails,
    artifact,
    upstream,
    manifest,
    manifestEntries,
    imageSizeBytes: imageSize(manifestEntries),
    isHelmChart,
    displayEcosystem,
    layerHistory: layerHistoryByPosition(history.data?.data ?? []),
    chartMetadata,
    expandedChild,
    setExpandedChild,
    childManifest,
    childEntries,
    childIsHelmChart,
    childLayerHistory: layerHistoryByPosition(childHistory.data?.data ?? []),
    sbomFilter,
    sbomStatus,
    entitlements,
    entitled,
    advisoryVerdict,
    canRetrySBOM: me.permissions.includes("sbom:retry"),
    canWriteGovernance: me.permissions.includes("governance:write"),
  };
}

export type PackageDetailModel = ReturnType<typeof usePackageDetail>;
