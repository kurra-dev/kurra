// All of the pane's queries and derived selection state, in one place so the section components stay presentational.
// The logic is the old screen's (web/src/screens/package-detail/index.tsx), reorganized.
import { useEffect, useMemo, useState } from "react";

import { useTenantMe } from "../../lib/auth";
import { splitCatalogEcosystem } from "../../lib/ecosystem-id";
import {
  useAdvisoryVerdicts,
  useArtifact,
  useArtifactDetails,
  useEntitlements,
  useOCIBuildInfo,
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
import { isPublishedWithProvenance } from "./ecosystem";
import {
  groupKey,
  imagePlatforms,
  imageSize,
  isHelmChartManifest,
  lastPathSegment,
  bottleDigestOf,
  manifestDigestOf,
  manifestPathPrefix,
  isEcosystem,
  isMultiFileEcosystem,
  isOCIEcosystem,
  parsePyPIFilename,
  rowsForVersion,
  duplicatedRows,
  selectionKey,
} from "./format";

export interface PackageDetailInput {
  ecosystem: string;
  name: string;
  version?: string;
  path?: string;
  /** Which registry's copy, when two cached the same version and path. */
  storageKey?: string;
  onVersionChange?: (
    version: string,
    path: string,
    storageKey?: string,
  ) => void;
}

export type Selection = {
  version: string;
  path: string;
  /** Set only when another row shares the version and path. */
  storageKey?: string;
};

export type PyPIRow = ArtifactSummary & {
  parsed: { version: string; type: "sdist" | "wheel" | "other"; tag: string };
};

/** Group key for PyPI files whose version can't be read from the file name. Never shown: the label is a message. */
export const UNKNOWN_PYPI = "(unknown)";

export function usePackageDetail(input: PackageDetailInput) {
  const { ecosystem, name, onVersionChange } = input;
  const me = useTenantMe();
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

  // Rows two registries both cached: only these need a storage key to be told apart.
  const dups = useMemo(() => duplicatedRows(versionList), [versionList]);

  const [picked, setPicked] = useState<Selection | undefined>(
    input.version !== undefined || input.path !== undefined
      ? {
          version: input.version ?? "",
          path: input.path ?? "",
          storageKey: input.storageKey,
        }
      : undefined,
  );

  // A link without a storage key to a duplicated file opens the most recently cached copy, and says which.
  const selected = useMemo(() => {
    if (!picked) return picked;
    // A link that names a version but no file opens that version's most recently cached file.
    const named =
      picked.path === "" && picked.version !== ""
        ? versionList.find((v) => v.version === picked.version)
        : undefined;
    const target = named ? { ...picked, path: named.path } : picked;
    if (target.storageKey) return target;
    if (!dups.has(selectionKey(target.version, target.path))) return target;
    const first = versionList.find(
      (v) => v.version === target.version && v.path === target.path,
    );
    return first ? { ...target, storageKey: first.storage_key } : target;
  }, [picked, dups, versionList]);

  function applySelection(version: string, path: string, storageKey?: string) {
    const key = dups.has(selectionKey(version, path)) ? storageKey : undefined;
    setPicked({ version, path, storageKey: key });
    onVersionChange?.(version, path, key);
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
    if (first) applySelection(first.version, first.path, first.storage_key);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [picked, tags.isLoading, usingTags, versionList.length]);

  // Back/Forward changed the URL's selection under us: follow it.
  useEffect(() => {
    if (input.version === undefined && input.path === undefined) return;
    const next = {
      version: input.version ?? "",
      path: input.path ?? "",
      storageKey: input.storageKey,
    };
    setPicked((cur) =>
      cur &&
      cur.version === next.version &&
      cur.path === next.path &&
      cur.storageKey === next.storageKey
        ? cur
        : next,
    );
  }, [input.version, input.path, input.storageKey]);

  const manifestDigest = manifestDigestOf(selected?.path);
  const currentTag = tagList.find((t) => t.manifest_digest === manifestDigest);

  const isOCI = isOCIEcosystem(ecosystem);
  const isMultiFile = isMultiFileEcosystem(ecosystem);
  const isPyPI = isEcosystem(ecosystem, "pypi");
  const isNpm = isEcosystem(ecosystem, "npm");
  const isHomebrew = isEcosystem(ecosystem, "homebrew");
  const hasPublishedProvenance = isPublishedWithProvenance(ecosystem);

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
  // A row's lookup names its storage key only when it has a twin, so a lone row's query is the one it always was.
  const detailTarget = (r: ArtifactSummary) => ({
    version: r.version,
    path: r.path,
    storage_key: dups.has(selectionKey(r.version, r.path))
      ? r.storage_key
      : undefined,
  });

  // An image's manifest is shown as its layers, not as files.
  const multiFileRows = isPyPI
    ? pypiGroupRows
    : isOCI && manifestDigest
      ? []
      : platformRows;
  const multiFileDetails = useArtifactDetails(
    tenantID,
    ecosystem,
    name,
    multiFileRows.map(detailTarget),
  );

  const artifact = useArtifact(
    tenantID,
    {
      ecosystem,
      name,
      version: selected?.version,
      path: selected?.path,
      storage_key: selected?.storageKey,
    },
    // Wait for the version list: it is what says whether a link without a storage key names a duplicated file.
    Boolean(selected) && !versions.isPending,
  );

  // The copies of the selected file, when two registries cached it: their checksums say whether they differ.
  const copies = useMemo(
    () =>
      selected && dups.has(selectionKey(selected.version, selected.path))
        ? versionList.filter(
            (v) => v.version === selected.version && v.path === selected.path,
          )
        : [],
    [selected, dups, versionList],
  );
  const copyDetails = useArtifactDetails(
    tenantID,
    ecosystem,
    name,
    copies.map(detailTarget),
  );
  const copyChecksums = copyDetails.map((q) => q.data?.checksums.sha256);
  const copiesDiffer =
    copyChecksums.length > 1 &&
    copyChecksums.every(Boolean) &&
    new Set(copyChecksums).size > 1;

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

  // A multi-arch index holds one image per platform: the reader picks one, and its structure and history are what the
  // page shows. Until they pick, it is the first platform kurra has seen the layers of.
  const platforms = useMemo(
    () => imagePlatforms(manifestEntries),
    [manifestEntries],
  );
  const [pickedPlatform, setPickedPlatform] = useState<string | undefined>(
    undefined,
  );
  useEffect(() => {
    setPickedPlatform(undefined);
  }, [manifestDigest]);
  const platformDigest =
    pickedPlatform ??
    (platforms.find((p) => p.image_size_bytes !== undefined) ?? platforms[0])
      ?.digest ??
    "";
  const platformManifest = useOCIManifest(
    tenantID,
    { ecosystem, name, digest: platformDigest },
    Boolean(platformDigest),
  );
  const platformEntries = useMemo(
    () => platformManifest.data?.data ?? [],
    [platformManifest.data],
  );
  const platformConfigDigest =
    platformEntries.find((e) => e.role === "config")?.digest ?? "";
  const platformHistory = useOCIImageHistory(
    tenantID,
    { ecosystem, name, config_digest: platformConfigDigest },
    Boolean(platformConfigDigest),
  );
  // The image the page describes: the picked platform of an index, else the manifest itself.
  const isImageIndex = platforms.length > 0;
  const imageEntries = isImageIndex ? platformEntries : manifestEntries;
  const imageHistory = (isImageIndex ? platformHistory : history).data?.data;
  const imageLoading = (isImageIndex ? platformManifest : manifest).isLoading;
  // Build info is recorded for an image pulled through a Docker mirror; a chart or a hosted image has none. It waits
  // for the manifest, which says whether the digest is an index's (whose platform image it is asked for) or an image's.
  const imageDigest = isImageIndex ? platformDigest : manifestDigest;
  const catalog = splitCatalogEcosystem(ecosystem);
  const buildInfo = useOCIBuildInfo(
    tenantID,
    { name, digest: imageDigest },
    catalog.ecosystem === "docker" &&
      !catalog.hosted &&
      manifest.isSuccess &&
      !isHelmChart &&
      Boolean(imageDigest),
  );

  // An SBOM covers one image or chart, keyed by its manifest digest (a multi-arch index has none: each platform image
  // has its own, so it follows the platform shown), or one homebrew bottle, keyed by the bottle's digest. An image's
  // waits for the manifest, which says whether the digest is an index's.
  const sbomDigest = isHomebrew ? bottleDigestOf(selected?.path) : imageDigest;
  const sbomFilter = { ecosystem, name, digest: sbomDigest };
  const sbomStatus = useSBOMStatus(
    tenantID,
    sbomFilter,
    Boolean(sbomDigest) && (isHomebrew || manifest.isSuccess),
  );

  const entitlements = useEntitlements(me.organization.id);
  // A plan this caller can't read (null, no organization role) locks nothing: the server decides.
  const entitled = (flag: keyof DetailEntitlements) =>
    entitlements.data === null || entitlements.data?.[flag] === true;
  // The route 404s harmlessly on OSS.
  const advisoryVerdicts = useAdvisoryVerdicts(tenantID, true);
  const advisoryVerdict = advisoryVerdicts.data?.find(
    (v) =>
      v.ecosystem === ecosystem &&
      v.name === name &&
      v.version === selected?.version,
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
    dups,
    copies,
    copiesDiffer,
    manifestDigest,
    currentTag,
    isOCI,
    isMultiFile,
    isPyPI,
    isNpm,
    isHomebrew,
    hasPublishedProvenance,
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
    imageSizeBytes: imageSize(imageEntries),
    isHelmChart,
    displayEcosystem,
    chartMetadata,
    platforms,
    platformDigest,
    setPlatformDigest: setPickedPlatform,
    isImageIndex,
    imageEntries,
    imageHistory: imageHistory ?? [],
    imageLoading,
    buildInfo,
    sbomFilter,
    sbomStatus,
    entitlements,
    entitled,
    advisoryVerdict,
    canRetrySBOM: me.permissions.includes("sbom:retry"),
    canWriteGovernance: me.permissions.includes("governance:write"),
    canAdminRegistries: me.permissions.includes("registries:admin"),
  };
}

export type PackageDetailModel = ReturnType<typeof usePackageDetail>;
