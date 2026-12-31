// Copy for the package detail pane, in the active locale. Call the hook once per component.
import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import type { SeverityLevel } from "@/components/severity-pill";
import { useFormat } from "@/lib/i18n";

/** Where a manual decision applies: one version, or every version of a package. */
export type DecisionScope = "version" | "package";

export type MavenClassifier = "sources" | "javadoc" | "pom" | "none";
export type PyPIFileType = "sdist" | "wheel" | "other";
/** The spec types a manifest entry's role as a string: "config", "layer" or "manifest". */
export type OciRole = string;

export const PRICING_HREF = "https://kurra.dev/pricing";

export function usePackageDetailMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      // States
      loadingLabel: t({
        id: "package-detail.state.loading",
        message: "Loading package",
        comment:
          "Accessible name of the loading placeholder while a package's details load.",
      }),
      notCachedTitle: t({
        id: "package-detail.state.not-cached-title",
        message: "No cached versions",
        comment:
          "Title of the empty state shown when Kurra has no cached version of the selected package.",
      }),
      notCachedBody: t({
        id: "package-detail.state.not-cached-body",
        message:
          "Kurra caches a package the first time a client requests it through a registry. Request it from a client to see it here.",
        comment:
          "Body of the empty state shown when a package has no cached versions.",
      }),
      selectionNotCachedTitle: t({
        id: "package-detail.state.selection-not-cached-title",
        message: "Nothing cached for this selection",
        comment:
          "Title of the empty state shown when the selected version or file has no cached copy.",
      }),
      selectionNotCachedBody: t({
        id: "package-detail.state.selection-not-cached-body",
        message:
          "Kurra has no cached copy of the selected version. Choose another version, or request this one from a client.",
        comment:
          "Body of the empty state shown when the selected version has no cached copy.",
      }),
      loadErrorTitle: t({
        id: "package-detail.state.load-error-title",
        message: "Couldn't load package",
        comment:
          "Title of the error shown when a package's details fail to load.",
      }),
      retry: t({
        id: "package-detail.state.retry",
        message: "Try again",
        comment:
          "Button that repeats the request that failed to load a package.",
      }),

      // Header and actions menu
      actions: t({
        id: "package-detail.header.actions",
        message: "Actions",
        comment:
          "Button that opens the menu of actions for the selected package version.",
      }),
      downloadFile: t({
        id: "package-detail.header.download-file",
        message: "Download file",
        comment: "Menu item that downloads the selected cached file.",
      }),
      downloadPreparing: t({
        id: "package-detail.header.download-preparing",
        message: "Preparing download",
        comment: "Menu item text while a download link is being created.",
      }),
      downloadTagOnly: t({
        id: "package-detail.header.download-tag-only",
        message: "Kurra has no file to download for this tag.",
        comment:
          "Reason the Download file menu item isn't available for an image or chart tag that has no stored file, such as a tag pulled from a mirror and relayed without being stored.",
      }),
      copyInstall: t({
        id: "package-detail.header.copy-install",
        message: "Copy install command",
        comment:
          "Menu item that copies the command a client runs to install this package version.",
      }),
      copyPageLink: t({
        id: "package-detail.header.copy-page-link",
        message: "Copy page link",
        comment: "Menu item that copies the web address of this page.",
      }),
      copied: t({
        id: "package-detail.header.copied",
        message: "Copied to clipboard",
        comment: "Notification after a value was copied to the clipboard.",
      }),
      downloadFailed: (reason: string) =>
        t({
          id: "package-detail.header.download-failed",
          message: `Couldn't get a download link. ${reason}`,
          comment:
            "Notification when requesting a download link for a file failed. The placeholder is a sentence that says why.",
        }),
      downloadUnavailable: t({
        id: "package-detail.header.download-unavailable",
        message: "Download isn't available for this file",
        comment:
          "Notification when Kurra can't offer a download link, for example because the file is no longer in storage or a decision stops it.",
      }),
      needGovernanceWrite: t({
        id: "package-detail.header.need-governance-write",
        message:
          "Setting a manual decision needs the governance:write permission. Ask an administrator for access.",
        comment:
          "Reason a manual decision action isn't available. governance:write is a permission key and stays as written.",
      }),
      needGovernanceEntitlement: t({
        id: "package-detail.header.need-governance-entitlement",
        message: "Manual decisions require the Enterprise plan.",
        comment:
          "Reason a manual decision action isn't available. Enterprise is a plan name.",
      }),
      exceptionMenu: t({
        id: "package-detail.header.add-exception",
        message: "Add exception",
        comment:
          "Menu item that lets a blocked package or version through despite the block. Opens a dialog.",
      }),
      blockMenu: (scope: DecisionScope) =>
        scope === "package"
          ? t({
              id: "package-detail.header.block-package",
              message: "Block package",
              comment:
                "Menu item that blocks every version of the package. Opens a dialog.",
            })
          : t({
              id: "package-detail.header.block-version",
              message: "Block version",
              comment:
                "Menu item that blocks the selected version. Opens a dialog.",
            }),
      clearMenu: t({
        id: "package-detail.header.clear-decision",
        message: "Clear manual decision",
        comment:
          "Menu item that removes a manual decision so the automatic rules apply again. Opens a dialog.",
      }),

      // Version controls
      versionLabel: t({
        id: "package-detail.controls.version",
        message: "Version",
        comment: "Label of the control that selects a package version.",
      }),
      tagLabel: t({
        id: "package-detail.controls.tag",
        message: "Tag",
        comment:
          "Label of the control that selects an image tag. A tag is a name for an image version.",
      }),
      platformLabel: t({
        id: "package-detail.controls.platform",
        message: "Platform",
        comment:
          "Label of the control that selects an operating system and architecture.",
      }),
      registryControlLabel: t({
        id: "package-detail.controls.registry",
        message: "Registry",
        comment:
          "Label of the control that selects which registry's cached copy of a file to show, when two registries cached the same file.",
      }),
      unknownRegistry: t({
        id: "package-detail.controls.unknown-registry",
        message: "Unknown registry",
        comment:
          "Option in the registry list for a cached copy whose registry Kurra no longer knows.",
      }),
      fileFromRegistry: (file: string, registry: string) =>
        t({
          id: "package-detail.controls.file-from-registry",
          message: `${{ file }} from ${{ registry }}`,
          comment:
            "Option for one cached file when another registry cached the same file. The first placeholder is a file or platform name, the second the name of the registry that cached it.",
        }),
      selectVersion: t({
        id: "package-detail.controls.select-version",
        message: "Select a version",
        comment: "Placeholder of the version control.",
      }),
      selectTag: t({
        id: "package-detail.controls.select-tag",
        message: "Select a tag",
        comment: "Placeholder of the tag control.",
      }),
      selectPlatform: t({
        id: "package-detail.controls.select-platform",
        message: "Select a platform",
        comment: "Placeholder of the platform control.",
      }),
      loadMoreVersions: t({
        id: "package-detail.controls.load-more-versions",
        message: "Load more versions",
        comment:
          "Button that loads the next batch of versions into the version list.",
      }),
      loadingMoreVersions: t({
        id: "package-detail.controls.loading-more-versions",
        message: "Loading versions",
        comment: "Button text while the next batch of versions loads.",
      }),
      versionWithFiles: (version: string, count: number) =>
        t({
          id: "package-detail.controls.version-with-files",
          message: `${{ version }} (${plural(count, {
            one: "# file",
            other: "# files",
          })})`,
          comment:
            "Option in the version list for a version that has several cached files. The first placeholder is the version, for example 2.10.1. The number is the file count.",
        }),
      versionWithPlatforms: (version: string, count: number) =>
        t({
          id: "package-detail.controls.version-with-platforms",
          message: `${{ version }} (${plural(count, {
            one: "# platform",
            other: "# platforms",
          })})`,
          comment:
            "Option in the version list for a Terraform provider version that has several platforms. The first placeholder is the version. The number is the platform count.",
        }),
      unknownVersion: t({
        id: "package-detail.controls.unknown-version",
        message: "Unknown version",
        comment:
          "Option in the PyPI version list for files whose version Kurra can't read from the file name.",
      }),
      unspecifiedPlatform: t({
        id: "package-detail.controls.unspecified-platform",
        message: "Unspecified",
        comment: "Platform name when a cached file records none.",
      }),

      // Banners
      pypiGroupingTitle: t({
        id: "package-detail.banner.pypi-title",
        message: "Versions come from file names",
        comment: "Title of a warning on PyPI packages.",
      }),
      pypiGrouping: t({
        id: "package-detail.banner.pypi-body",
        message:
          "Kurra caches PyPI files without a version, so it reads each version from the file name. A version can be missing if a file name doesn't follow the standard format.",
        comment: "Body of a warning on PyPI packages.",
      }),
      copiesDifferTitle: t({
        id: "package-detail.banner.copies-differ-title",
        message: "Registries cached different files",
        comment:
          "Title of a warning when two registries cached a file with the same name and version but different contents.",
      }),
      copiesDiffer: t({
        id: "package-detail.banner.copies-differ-body",
        message:
          "More than one registry cached this file, and the copies have different checksums. You are viewing one of them; pick another under Registry to compare.",
        comment:
          "Body of a warning when two registries cached a file with the same name and version but different contents. Registry is the label of a control.",
      }),
      helmMechanics: t({
        id: "package-detail.banner.helm-body",
        message:
          "A Helm chart is an OCI artifact: a manifest plus blobs, with one content layer. Kurra reads Chart.yaml from the config layer.",
        comment:
          "Information banner on Helm charts. Chart.yaml is a file name and stays as written.",
      }),

      // Sidebar
      sidebarName: t({
        id: "package-detail.sidebar.name",
        message: "Package details",
        comment:
          "Accessible name of the sidebar that lists facts about the selected version.",
      }),
      cachedPanel: t({
        id: "package-detail.sidebar.cached-panel",
        message: "Cached",
        comment:
          "Heading of the panel with caching facts: when it was cached, last accessed and served.",
      }),
      publishedAt: t({
        id: "package-detail.sidebar.published-at",
        message: "Published",
        comment:
          "Label of the time the upstream registry published this version.",
      }),
      cachedAt: t({
        id: "package-detail.sidebar.cached-at",
        message: "Cached",
        comment: "Label of the time the version was cached.",
      }),
      upstream: t({
        id: "package-detail.sidebar.upstream",
        message: "Upstream",
        comment:
          "Label of the external registry the package was fetched from. Not a Kurra registry.",
      }),
      upstreamUnknown: t({
        id: "package-detail.sidebar.upstream-unknown",
        message: "Not recorded",
        comment:
          "Value of the Upstream row when Kurra didn't record where the package came from.",
      }),
      viewOn: (source: string) =>
        t({
          id: "package-detail.sidebar.view-on",
          message: `View on ${{ source }}`,
          comment:
            "Link to the package's page on its public registry. The placeholder is the registry name, for example npm Registry.",
        }),
      packagePageName: (label: string) =>
        t({
          id: "package-detail.sidebar.package-page-name",
          message: `${{ label }}, package page`,
          comment:
            "Accessible name of a link to the package's page on the upstream registry. Starts with the visible link text, which is the registry name and host.",
        }),
      mirrorName: (label: string) =>
        t({
          id: "package-detail.sidebar.mirror-name",
          message: `${{ label }}, open mirror`,
          comment:
            "Accessible name of a link to the Kurra mirror the package came through. Starts with the visible link text, which is the mirror name and host.",
        }),
      mirrorShort: t({
        id: "package-detail.sidebar.mirror-short",
        message: "Mirror",
        comment:
          "Short link beside the upstream name that opens the Kurra mirror.",
      }),
      mirrorShortName: (name: string) =>
        t({
          id: "package-detail.sidebar.mirror-short-name",
          message: `Mirror: ${{ name }}`,
          comment:
            "Accessible name of the short Mirror link. Starts with the visible text. The placeholder is the mirror name.",
        }),
      lastAccessed: t({
        id: "package-detail.sidebar.last-accessed",
        message: "Last accessed",
        comment: "Label of the last time a client requested this version.",
      }),
      timeJustNow: t({
        id: "package-detail.time.just-now",
        message: "just now",
        comment:
          "A time less than a minute ago, shown on its own or after text such as Last checked.",
      }),
      timeExact: (dateTime: string) =>
        t({
          id: "package-detail.time.exact",
          message: `${{ dateTime }} UTC`,
          comment:
            "Tooltip on a relative time: the exact moment, written in UTC. The placeholder is a date and time.",
        }),
      timesServed: t({
        id: "package-detail.sidebar.times-served",
        message: "Times served",
        comment:
          "Label of how many times Kurra has served this file to clients.",
      }),
      resolved: t({
        id: "package-detail.sidebar.resolved",
        message: "Resolved",
        comment:
          "Label of the time an image tag was last resolved to a manifest.",
      }),
      sizePanel: t({
        id: "package-detail.sidebar.size-panel",
        message: "Size and identity",
        comment:
          "Heading of the panel with the path, size and digest of the version.",
      }),
      size: t({
        id: "package-detail.sidebar.size",
        message: "Size",
        comment: "Label of the size of a file.",
      }),
      compressedSize: t({
        id: "package-detail.sidebar.compressed-size",
        message: "Compressed size",
        comment:
          "Label of the total compressed size of an image's config and layers.",
      }),
      path: t({
        id: "package-detail.sidebar.path",
        message: "Path",
        comment: "Label of the storage path of a cached file.",
      }),
      noPath: t({
        id: "package-detail.sidebar.no-path",
        message: "None",
        comment: "Value of the Path row when there is no path.",
      }),
      platform: t({
        id: "package-detail.sidebar.platform",
        message: "Platform",
        comment: "Label of the operating system and architecture of a file.",
      }),
      mediaType: t({
        id: "package-detail.sidebar.media-type",
        message: "Media type",
        comment: "Label of the media type of an image manifest.",
      }),
      manifestDigest: t({
        id: "package-detail.sidebar.manifest-digest",
        message: "Manifest digest",
        comment: "Label of the digest that identifies an image manifest.",
      }),
      checksumsPanel: t({
        id: "package-detail.sidebar.checksums-panel",
        message: "Checksums",
        comment: "Heading of the panel with checksums of the file.",
      }),
      sha256: t({
        id: "package-detail.sidebar.sha256",
        message: "SHA-256",
        comment: "Name of a checksum algorithm. Don't translate.",
      }),
      sha1: t({
        id: "package-detail.sidebar.sha1",
        message: "SHA-1",
        comment: "Name of a checksum algorithm. Don't translate.",
      }),
      sri: t({
        id: "package-detail.sidebar.sri",
        message: "SRI hash",
        comment:
          "Label of a Subresource Integrity hash, a checksum in the format browsers and npm use.",
      }),
      summaryPanel: t({
        id: "package-detail.sidebar.summary-panel",
        message: "Version summary",
        comment:
          "Heading of the panel that summarizes all cached files of a version.",
      }),
      namespace: t({
        id: "package-detail.sidebar.namespace",
        message: "Namespace",
        comment: "Label of a Terraform provider's namespace.",
      }),
      module: t({
        id: "package-detail.sidebar.module",
        message: "Module",
        comment: "Label of a Go module path.",
      }),
      groupArtifact: t({
        id: "package-detail.sidebar.group-artifact",
        message: "Group and artifact",
        comment: "Label of a Maven group ID and artifact ID.",
      }),
      filesCached: t({
        id: "package-detail.sidebar.files-cached",
        message: "Files cached",
        comment: "Label of how many files of the version are cached.",
      }),
      filesCachedOf: (n: number, total: number) =>
        t({
          id: "package-detail.sidebar.files-cached-of",
          message: `${{ n: format.number(n) }} of ${{ total: format.number(total) }}`,
          comment:
            "Number of cached files out of the number a Go module version has, for example 2 of 3.",
        }),
      filesCachedN: (n: number) =>
        t({
          id: "package-detail.sidebar.files-cached-n",
          message: `${{ n: format.number(n) }} cached`,
          comment: "Number of cached files, for example 4 cached.",
        }),
      mostRecent: t({
        id: "package-detail.sidebar.most-recent",
        message: "Most recently cached",
        comment: "Label of the time the newest file of the version was cached.",
      }),
      totalServed: t({
        id: "package-detail.sidebar.total-served",
        message: "Total times served",
        comment:
          "Label of how many times Kurra served any file of the version.",
      }),
      tagPulledNote: t({
        id: "package-detail.sidebar.tag-pulled-note",
        message: "Kurra has no checksum or serve history for this manifest.",
        comment:
          "Note shown for an image or chart whose manifest has no stored file record, such as a tag pulled from a mirror and relayed without being stored.",
      }),
      copyLabel: (noun: string) =>
        t({
          id: "package-detail.sidebar.copy-label",
          message: `Copy ${{ noun }}`,
          comment:
            "Accessible name of a button that copies a value. The placeholder names the value in lowercase, for example Copy SHA-256.",
        }),
      copyPathNoun: t({
        id: "package-detail.sidebar.copy-path-noun",
        message: "path",
        comment: "Lowercase name of a file path, used after Copy.",
      }),
      copySha256Noun: t({
        id: "package-detail.sidebar.copy-sha256-noun",
        message: "SHA-256",
        comment:
          "Name of the checksum, used after Copy. Don't translate the algorithm name.",
      }),
      copySha1Noun: t({
        id: "package-detail.sidebar.copy-sha1-noun",
        message: "SHA-1",
        comment:
          "Name of the checksum, used after Copy. Don't translate the algorithm name.",
      }),
      copySriNoun: t({
        id: "package-detail.sidebar.copy-sri-noun",
        message: "SRI hash",
        comment: "Name of the Subresource Integrity hash, used after Copy.",
      }),
      copyManifestDigestNoun: t({
        id: "package-detail.sidebar.copy-manifest-digest-noun",
        message: "manifest digest",
        comment: "Lowercase name of an image manifest digest, used after Copy.",
      }),
      sha256Of: (file: string) =>
        t({
          id: "package-detail.sidebar.sha256-of",
          message: `SHA-256 of ${{ file }}`,
          comment:
            "Name of a checksum, used after Copy. The placeholder is a file name.",
        }),

      // Files tables
      filesPanel: t({
        id: "package-detail.files.panel",
        message: "Files",
        comment: "Heading of the table of cached files of a version.",
      }),
      platformsPanel: t({
        id: "package-detail.files.platforms-panel",
        message: "Platforms",
        comment: "Heading of the table of Terraform provider platforms.",
      }),
      filesTableCaption: t({
        id: "package-detail.files.table-caption",
        message: "Files of this version",
        comment: "Accessible name of the table of cached files.",
      }),
      platformsTableCaption: t({
        id: "package-detail.files.platforms-table-caption",
        message: "Platforms of this version",
        comment: "Accessible name of the table of platforms.",
      }),
      colFile: t({
        id: "package-detail.files.col-file",
        message: "File",
        comment: "Column header: file name. Noun.",
      }),
      colType: t({
        id: "package-detail.files.col-type",
        message: "Type",
        comment:
          "Column header: the kind of PyPI file, such as wheel or source distribution.",
      }),
      colTag: t({
        id: "package-detail.files.col-tag",
        message: "Tag",
        comment: "Column header: the compatibility tag of a PyPI wheel.",
      }),
      colSize: t({
        id: "package-detail.files.col-size",
        message: "Size",
        comment: "Column header: file size.",
      }),
      colSha256: t({
        id: "package-detail.files.col-sha256",
        message: "SHA-256",
        comment: "Column header: checksum. Don't translate the algorithm name.",
      }),
      colRegistry: t({
        id: "package-detail.files.col-registry",
        message: "Registry",
        comment:
          "Column header: the registry that cached the file. Shown only when two registries cached the same file.",
      }),
      colPlatform: t({
        id: "package-detail.files.col-platform",
        message: "Platform",
        comment: "Column header: operating system and architecture.",
      }),
      colFilename: t({
        id: "package-detail.files.col-filename",
        message: "File name",
        comment: "Column header: file name.",
      }),
      colDownload: t({
        id: "package-detail.files.col-download",
        message: "Download",
        comment: "Column header of the column of download buttons. Noun.",
      }),
      colServed: t({
        id: "package-detail.files.col-served",
        message: "Times served",
        comment: "Column header: how many times Kurra served the file.",
      }),
      colSignature: t({
        id: "package-detail.files.col-signature",
        message: "Signature",
        comment: "Column header: whether the file's signature was verified.",
      }),
      colClassifier: t({
        id: "package-detail.files.col-classifier",
        message: "Classifier",
        comment: "Column header: Maven classifier, such as sources or javadoc.",
      }),
      colRole: t({
        id: "package-detail.files.col-role",
        message: "Role",
        comment: "Column header: what a Go module file contains.",
      }),
      downloadFileName: (file: string) =>
        t({
          id: "package-detail.files.download-file-name",
          message: `Download ${{ file }}`,
          comment:
            "Accessible name of the button that downloads one file. The placeholder is the file name.",
        }),
      loadingCell: t({
        id: "package-detail.files.loading-cell",
        message: "Loading",
        comment: "Text in a table cell while its value loads.",
      }),
      noChecksum: t({
        id: "package-detail.files.no-checksum",
        message: "No checksum",
        comment: "Accessible name of an empty checksum cell.",
      }),
      verified: t({
        id: "package-detail.files.verified",
        message: "Verified",
        comment: "Status: the signature was verified.",
      }),
      notVerified: t({
        id: "package-detail.files.not-verified",
        message: "Not verified",
        comment: "Status: Kurra has no verified signature for this file.",
      }),
      classifier: (kind: MavenClassifier) => {
        switch (kind) {
          case "sources":
            return t({
              id: "package-detail.files.classifier-sources",
              message: "Sources",
              comment: "Maven classifier for the source code archive.",
            });
          case "javadoc":
            return t({
              id: "package-detail.files.classifier-javadoc",
              message: "Javadoc",
              comment:
                "Maven classifier for the generated documentation archive.",
            });
          case "pom":
            return t({
              id: "package-detail.files.classifier-pom",
              message: "POM",
              comment: "Maven classifier for the project descriptor file.",
            });
          default:
            return t({
              id: "package-detail.files.classifier-none",
              message: "None",
              comment:
                "Maven classifier value for the main archive, which has no classifier.",
            });
        }
      },
      pypiType: (kind: PyPIFileType) => {
        switch (kind) {
          case "sdist":
            return t({
              id: "package-detail.files.pypi-sdist",
              message: "Source distribution",
              comment: "Kind of PyPI file: an archive of source code.",
            });
          case "wheel":
            return t({
              id: "package-detail.files.pypi-wheel",
              message: "Wheel",
              comment:
                "Kind of PyPI file: a built distribution in the wheel format.",
            });
          default:
            return t({
              id: "package-detail.files.pypi-other",
              message: "Other",
              comment:
                "Kind of PyPI file that is neither a wheel nor a source distribution.",
            });
        }
      },
      goRole: (key: string) => {
        switch (key) {
          case "info":
            return t({
              id: "package-detail.files.go-info",
              message: "Version metadata (JSON)",
              comment: "Role of the info file of a Go module version.",
            });
          case "mod":
            return t({
              id: "package-detail.files.go-mod",
              message: "go.mod contents",
              comment:
                "Role of the go.mod file of a Go module version. go.mod is a file name.",
            });
          case "zip":
            return t({
              id: "package-detail.files.go-zip",
              message: "Module source archive",
              comment: "Role of the zip file of a Go module version.",
            });
          default:
            return key;
        }
      },

      // Images and charts
      layersPanel: t({
        id: "package-detail.oci.layers-panel",
        message: "Layers",
        comment: "Heading of the table of an image's config and layers.",
      }),
      chartContentsPanel: t({
        id: "package-detail.oci.chart-contents-panel",
        message: "Chart contents",
        comment: "Heading of the table of a Helm chart's parts.",
      }),
      colStep: t({
        id: "package-detail.oci.col-step",
        message: "Step",
        comment:
          "Column header: the number of an instruction in an image's Dockerfile, counted from the first.",
      }),
      colInstruction: t({
        id: "package-detail.oci.col-instruction",
        message: "Instruction",
        comment:
          "Column header: the Dockerfile instruction that built this part of the image, such as RUN or COPY.",
      }),
      stepLabel: (n: number) =>
        t({
          id: "package-detail.oci.step-label",
          message: `Step ${{ n: format.number(n) }}`,
          comment:
            "Accessible name of a row in the table of an image's Dockerfile instructions. The number is the step's position.",
        }),
      colChartPart: t({
        id: "package-detail.oci.col-chart-part",
        message: "Content",
        comment: "Column header: which part of a Helm chart the row is.",
      }),
      colMediaType: t({
        id: "package-detail.oci.col-media-type",
        message: "Media type",
        comment: "Column header: media type of a part.",
      }),
      colAdvisories: t({
        id: "package-detail.oci.col-advisories",
        message: "Advisories",
        comment: "Column header: advisory results for a layer.",
      }),
      layerAdvisoriesNotChecked: t({
        id: "package-detail.oci.advisories-not-checked",
        message: "Not checked",
        comment:
          "Cell value: Kurra doesn't check Docker or Helm layers against advisories.",
      }),
      layerAdvisoriesImageWide: t({
        id: "package-detail.oci.advisories-image-wide",
        message: "Whole image only",
        comment:
          "Cell value in an image layer's Advisories column: the image was checked against advisories as a whole, but its advisories cannot be traced to the layer that holds each package, so the image's Advisories panel holds them.",
      }),
      layerAdvisoriesNone: t({
        id: "package-detail.oci.advisories-none",
        message: "None",
        comment:
          "Cell value in an image layer's Advisories column: no advisory affects a package in this layer.",
      }),
      layerAdvisoriesShow: (
        step: number,
        c: {
          critical: number;
          high: number;
          moderate: number;
          low: number;
          other: number;
        },
      ) => {
        const n = format.number(step);
        const critical = format.number(c.critical);
        const high = format.number(c.high);
        const moderate = format.number(c.moderate);
        const low = format.number(c.low);
        const other = format.number(c.other);
        return t({
          id: "package-detail.oci.advisories-show-other",
          message: `Show the advisories for the layer of step ${{ n }}: ${{ critical }} critical, ${{ high }} high, ${{ moderate }} moderate, ${{ low }} low, ${{ other }} other`,
          comment:
            "Accessible name of the link in an image layer's Advisories column, which shows how many of the image's advisories affect a package in the layer that step made, at each severity. It shows only those advisories, in the Advisories panel. Other counts advisories of informational or unknown severity.",
        });
      },
      layerAdvisoriesOther: t({
        id: "package-detail.oci.advisories-other",
        message: "Informational or unknown severity",
        comment:
          "Tooltip on the last of an image layer's severity counts: advisories that are not critical, high, moderate or low.",
      }),
      manifestNotRecorded: t({
        id: "package-detail.oci.manifest-not-recorded",
        message: "Kurra hasn't recorded the structure of this manifest yet.",
        comment: "Shown when an image manifest's layers aren't recorded.",
      }),
      childNotRecorded: t({
        id: "package-detail.oci.child-not-recorded",
        message:
          "Kurra hasn't recorded the layers of this platform yet. Pull it through Kurra to see them.",
        comment:
          "Shown in place of the Dockerfile steps when the selected platform of a multi-arch image was never pulled.",
      }),
      layersLoading: t({
        id: "package-detail.oci.layers-loading",
        message: "Loading layers",
        comment: "Shown while the Dockerfile steps of an image load.",
      }),
      platformNotPulled: (platform: string) =>
        t({
          id: "package-detail.controls.platform-not-pulled",
          message: `${{ platform }} (not pulled)`,
          comment:
            "Option in the platform list for a platform nobody has pulled through Kurra. The placeholder is the platform, for example linux/amd64.",
        }),
      chartRole: (role: OciRole) => {
        switch (role) {
          case "layer":
            return t({
              id: "package-detail.oci.chart-archive",
              message: "Chart archive",
              comment: "Part of a Helm chart: the packaged chart file.",
            });
          case "config":
            return t({
              id: "package-detail.oci.chart-config",
              message: "Chart config",
              comment: "Part of a Helm chart: its configuration blob.",
            });
          default:
            return t({
              id: "package-detail.oci.chart-manifest",
              message: "Manifest",
              comment: "Part of a Helm chart: its manifest.",
            });
        }
      },
      chartMetadataPanel: t({
        id: "package-detail.oci.chart-metadata-panel",
        message: "Chart metadata",
        comment:
          "Heading of the panel with fields read from a Helm chart's Chart.yaml.",
      }),
      chartVersion: t({
        id: "package-detail.oci.chart-version",
        message: "Chart version",
        comment: "Label of the version of a Helm chart.",
      }),
      appVersion: t({
        id: "package-detail.oci.app-version",
        message: "App version",
        comment:
          "Label of the version of the application a Helm chart deploys.",
      }),
      description: t({
        id: "package-detail.oci.description",
        message: "Description",
        comment: "Label of a Helm chart's description.",
      }),
      dependencies: t({
        id: "package-detail.oci.dependencies",
        message: "Dependencies",
        comment: "Label of the charts a Helm chart depends on.",
      }),
      maintainers: t({
        id: "package-detail.oci.maintainers",
        message: "Maintainers",
        comment: "Label of the people who maintain a Helm chart.",
      }),
      chartNotParsed: t({
        id: "package-detail.oci.chart-not-parsed",
        message: "Kurra hasn't read Chart.yaml for this chart yet.",
        comment:
          "Shown when a Helm chart's metadata isn't recorded. Chart.yaml is a file name.",
      }),

      // Build info
      buildInfoPanel: t({
        id: "package-detail.build-info.panel",
        message: "Build info",
        comment:
          "Heading of the panel showing what a container image's build says about itself: its Dockerfile, source and the images it was built from.",
      }),
      buildInfoReportedBy: (host: string) =>
        t({
          id: "package-detail.build-info.reported-by",
          message: `Reported by ${{ host }}. The provenance is unsigned: Kurra checks it belongs to this image, not who wrote it.`,
          comment:
            "Panel description when Kurra read the image's build provenance. The placeholder is the registry host it came from, such as ghcr.io. Kurra checks the provenance names this image's digest, but nothing signs it, so who produced it and whether it is true cannot be checked.",
        }),
      buildInfoReportedByAnnotations: (host: string) =>
        t({
          id: "package-detail.build-info.reported-by-annotations",
          message: `Reported by ${{ host }} in the image's annotations, which are unsigned.`,
          comment:
            "Panel description when only the image's annotations are known, no provenance. The placeholder is the registry host, such as ghcr.io. Annotations are labels on the image that anyone who can push it can set.",
        }),
      buildInfoForPlatform: (platform: string) =>
        t({
          id: "package-detail.build-info.for-platform",
          message: `Shown for ${{ platform }}.`,
          comment:
            "Second sentence of the panel description on a multi-platform image. The placeholder is a platform such as linux/amd64.",
        }),
      buildInfoBaseImage: t({
        id: "package-detail.build-info.base-image",
        message: "Base image",
        comment:
          "Term: the image this image was built on top of, as the image's annotations name it.",
      }),
      buildInfoSource: t({
        id: "package-detail.build-info.source",
        message: "Source",
        comment: "Term: the source repository the image was built from.",
      }),
      buildInfoRevision: t({
        id: "package-detail.build-info.revision",
        message: "Revision",
        comment:
          "Term: the commit or ref of the source repository the image was built from.",
      }),
      buildInfoDockerfilePath: t({
        id: "package-detail.build-info.dockerfile-path",
        message: "Dockerfile path",
        comment: "Term: where the Dockerfile sits in the source repository.",
      }),
      buildInfoBuilder: t({
        id: "package-detail.build-info.builder",
        message: "Builder",
        comment:
          "Term: who or what ran the build, as the provenance names it (often a CI run URL).",
      }),
      buildInfoStatement: t({
        id: "package-detail.build-info.statement",
        message: "Provenance",
        comment:
          "Term: the kind of provenance statement read, such as SLSA provenance v1.",
      }),
      buildInfoMaterials: t({
        id: "package-detail.build-info.materials",
        message: "Pulled into the build",
        comment:
          "Heading of the list of images and repositories the build used: base images, build stages, tools.",
      }),
      buildInfoMaterialsHelp: t({
        id: "package-detail.build-info.materials-help",
        message:
          "Every image and repository the build used, as its provenance lists them: base images, build stages and tools.",
        comment: "One line under the heading of the list of build inputs.",
      }),
      colBuildInput: t({
        id: "package-detail.build-info.col-input",
        message: "Input",
        comment:
          "Column header: an image or source repository the build used, such as golang:1.26-alpine.",
      }),
      colBuildRole: t({
        id: "package-detail.build-info.col-role",
        message: "Role",
        comment:
          "Column header: what the input was to the build, such as the base image. Empty for an input the provenance does not say more about.",
      }),
      colBuildDigest: t({
        id: "package-detail.build-info.col-digest",
        message: "Digest",
        comment:
          "Column header: the content hash that pins the input, or a git commit for a repository.",
      }),
      buildInfoRoleBase: t({
        id: "package-detail.build-info.role-base",
        message: "Base image",
        comment:
          "Role of the build input whose digest is the one the image's own annotations name as its base image.",
      }),
      buildInfoFrontend: t({
        id: "package-detail.build-info.frontend",
        message: "Dockerfile syntax",
        comment:
          "Role of the build input that is the BuildKit frontend, the image that parses the Dockerfile rather than one the image is built from.",
      }),
      buildInfoRoleSource: t({
        id: "package-detail.build-info.role-source",
        message: "Source repository",
        comment: "Role of a build input that is a git repository.",
      }),
      buildInfoDockerfile: t({
        id: "package-detail.build-info.dockerfile",
        message: "Dockerfile",
        comment:
          "Heading of the part showing the image's Dockerfile, and the code block's label when its path is unknown.",
      }),
      buildInfoDockerfileHelp: t({
        id: "package-detail.build-info.dockerfile-help",
        message:
          "The file the image was built from, as its provenance recorded it: every build stage, with comments and arguments as written. Layers shows what ended up in the image instead: the final stage's steps, after the base image's own, so the two can look different.",
        comment:
          "One line under the Dockerfile heading, explaining why it differs from the Layers panel. Layers is the name of another panel on the page; keep it the same as that panel's heading.",
      }),
      buildInfoDockerfileTruncated: t({
        id: "package-detail.build-info.dockerfile-truncated",
        message:
          "The Dockerfile is longer than Kurra keeps; only its start is shown.",
        comment: "Note under a Dockerfile that was cut to a size limit.",
      }),
      buildInfoNoDockerfile: t({
        id: "package-detail.build-info.no-dockerfile",
        message:
          "The provenance carries no Dockerfile: the image was built with minimal provenance.",
        comment:
          "Shown in place of the Dockerfile when the image's provenance does not include it. Minimal is the name of a BuildKit provenance mode.",
      }),
      buildInfoSubjectMismatch: t({
        id: "package-detail.build-info.subject-mismatch",
        message:
          "The provenance does not name this image as what it describes, so it may belong to another build.",
        comment:
          "Warning when the provenance statement's subject is not this image's digest.",
      }),
      buildInfoSignedProvenance: t({
        id: "package-detail.build-info.signed-provenance",
        message:
          "This image also has build provenance its publisher signed, and Kurra verified it.",
        comment:
          "Note at the top of the Build info panel when the image carries signed provenance (a Sigstore-signed attestation) that was verified, unlike the unsigned build info below it.",
      }),
      buildInfoSeeProvenance: t({
        id: "package-detail.build-info.see-provenance",
        message: "See Provenance",
        comment:
          "Link from that note to the Provenance panel on the same page. Provenance is that panel's heading; keep it the same.",
      }),
      buildInfoPending: t({
        id: "package-detail.build-info.pending",
        message: "Reading the build provenance.",
        comment: "Shown while Kurra has yet to read the image's provenance.",
      }),
      buildInfoNone: t({
        id: "package-detail.build-info.none",
        message: "This image publishes no build provenance.",
        comment:
          "Shown when the image has no provenance statement to read. Its annotations, if any, are still shown.",
      }),
      buildInfoNotCached: t({
        id: "package-detail.build-info.not-cached",
        message:
          "Not read yet. This mirror reads build provenance only when a client's pull brings it through (Docker with the containerd image store does), so it costs the upstream nothing.",
        comment:
          "Shown when the mirror is set to read provenance only from what clients pulled and none has yet. Containerd is the name of a component; don't translate it.",
      }),
      buildInfoUnlinked: t({
        id: "package-detail.build-info.unlinked",
        message:
          "This image's index was recorded before Kurra kept build provenance, so it is not read.",
        comment: "Shown for an image recorded by an older version of Kurra.",
      }),
      buildInfoOff: t({
        id: "package-detail.build-info.off",
        message: "Build provenance is not read for this mirror.",
        comment:
          "Shown when the mirror's build info setting is off. The image's annotations, if any, are still shown.",
      }),
      buildInfoFailed: (reason: string) =>
        t({
          id: "package-detail.build-info.failed",
          message: `Couldn't read the build provenance: ${reason}`,
          comment:
            "Shown when reading the provenance failed. The placeholder is the server's reason, in English.",
        }),

      // SBOM
      sbomPanel: t({
        id: "package-detail.sbom.panel",
        message: "SBOM",
        comment:
          "Heading of the panel about the software bill of materials (SBOM).",
      }),
      sbomDescription: t({
        id: "package-detail.sbom.description",
        message:
          "A software bill of materials (SBOM) lists the components in this image or chart. Kurra generates it in CycloneDX format.",
        comment: "Description of the SBOM panel. CycloneDX is a format name.",
      }),
      sbomLocked: t({
        id: "package-detail.sbom.locked",
        message: "SBOM generation",
        comment:
          "Name of the feature, shown at the start of the sentence that says it requires the Enterprise plan.",
      }),
      sbomReady: t({
        id: "package-detail.sbom.ready",
        message: "Ready",
        comment: "Status of an SBOM that is generated and can be downloaded.",
      }),
      sbomFailed: t({
        id: "package-detail.sbom.failed",
        message: "Failed",
        comment: "Status of an SBOM whose generation failed.",
      }),
      sbomGenerating: t({
        id: "package-detail.sbom.generating",
        message: "Generating SBOM",
        comment: "Status text while an SBOM is being generated.",
      }),
      sbomDownload: t({
        id: "package-detail.sbom.download",
        message: "Download SBOM",
        comment: "Button that downloads the generated SBOM.",
      }),
      sbomRetry: t({
        id: "package-detail.sbom.retry",
        message: "Retry generation",
        comment: "Button that starts SBOM generation again after it failed.",
      }),
      sbomRetried: t({
        id: "package-detail.sbom.retried",
        message: "SBOM generation restarted",
        comment: "Notification after SBOM generation was started again.",
      }),
      sbomRetryFailed: t({
        id: "package-detail.sbom.retry-failed",
        message: "Couldn't retry SBOM generation",
        comment: "Notification when starting SBOM generation again failed.",
      }),
      sbomRegenerate: t({
        id: "package-detail.sbom.regenerate",
        message: "Regenerate",
        comment:
          "Button beside a ready SBOM that generates it again, for example to pick up details a newer Kurra records.",
      }),
      sbomRegenerated: t({
        id: "package-detail.sbom.regenerated",
        message: "Regenerating the SBOM",
        comment: "Notification after SBOM regeneration was started.",
      }),
      sbomRegenerateFailed: t({
        id: "package-detail.sbom.regenerate-failed",
        message: "Couldn't regenerate the SBOM",
        comment: "Notification when starting SBOM regeneration failed.",
      }),
      sbomFailedNoRetry: t({
        id: "package-detail.sbom.failed-no-retry",
        message:
          "SBOM generation failed. Ask a security manager or an administrator to retry it.",
        comment:
          "Shown to a person who can't retry SBOM generation. Security manager and administrator are role names.",
      }),
      sbomNone: t({
        id: "package-detail.sbom.none",
        message: "No SBOM has been generated for this image or chart yet.",
        comment: "Shown when no SBOM document exists.",
      }),
      sbomDescriptionBottle: t({
        id: "package-detail.sbom.description-bottle",
        message:
          "A software bill of materials (SBOM) describes what this bottle was built from. Homebrew embeds it in the bottle in SPDX format, and Kurra reads it when the bottle is cached.",
        comment:
          "Description of the SBOM panel for a Homebrew bottle. Homebrew is a product name, a bottle is its name for a prebuilt package, and SPDX is a format name.",
      }),
      sbomReadingBottle: t({
        id: "package-detail.sbom.reading-bottle",
        message: "Reading the bottle's SBOM",
        comment:
          "Status text while Kurra reads the SBOM out of a Homebrew bottle. A bottle is Homebrew's name for a prebuilt package.",
      }),
      sbomNoneBottle: t({
        id: "package-detail.sbom.none-bottle",
        message: "Kurra hasn't read this bottle's SBOM yet.",
        comment:
          "Shown when Kurra has not yet looked for the SBOM in a Homebrew bottle. A bottle is Homebrew's name for a prebuilt package.",
      }),
      sbomAbsent: t({
        id: "package-detail.sbom.absent",
        message: "This bottle has no SBOM Kurra can read.",
        comment:
          "Shown when a Homebrew bottle has no embedded SBOM, or one that is too large or not valid. A bottle is Homebrew's name for a prebuilt package.",
      }),

      // Advisories and signature
      advisoriesPanel: t({
        id: "package-detail.advisories.panel",
        message: "Advisories",
        comment:
          "Heading of the panel that lists published security advisories for this package version.",
      }),
      advisoriesNone: t({
        id: "package-detail.advisories.none",
        message: "None known",
        comment: "Status badge: no advisory is known for this version.",
      }),
      advisoriesNotAvailable: t({
        id: "package-detail.advisories.not-available",
        message:
          "No advisory result is available for this package, so nothing is known about its advisories.",
        comment:
          "Shown when the server returns no advisory result for the package. It doesn't say whether a check ran.",
      }),
      advisoriesNotChecked: t({
        id: "package-detail.advisories.not-checked",
        message:
          "Kurra hasn't checked this version against advisory data yet, so nothing is known about its advisories.",
        comment:
          "Shown when an advisory check is possible but hasn't produced a result for this version.",
      }),
      advisoriesTable: t({
        id: "package-detail.advisories.table",
        message: "Advisories",
        comment:
          "Accessible name of the table that lists the security advisories of this package version.",
      }),
      advisoriesColSeverity: t({
        id: "package-detail.advisories.col-severity",
        message: "Severity",
        comment:
          "Column header of the advisories table: how severe the advisory is, such as high or critical.",
      }),
      advisoriesColTitle: t({
        id: "package-detail.advisories.col-title",
        message: "Advisory",
        comment:
          "Column header of the advisories table: the advisory's title. Noun.",
      }),
      advisoriesColId: t({
        id: "package-detail.advisories.col-id",
        message: "ID",
        comment:
          "Column header of the advisories table: the advisory's identifier, such as a GHSA or CVE number.",
      }),
      viewAdvisoryName: (title: string) =>
        t({
          id: "package-detail.advisories.view-name",
          message: `View advisory: ${{ title }}, opens in a new tab`,
          comment:
            "Accessible name of the link to an advisory. The placeholder is the advisory title. Opens in a new browser tab.",
        }),
      advisoryComponent: (component: string) =>
        t({
          id: "package-detail.advisories.component",
          message: `In the bundled ${{ component }}`,
          comment:
            "Under an advisory's title: the advisory is against a component this package bundles, not the package's own code. The placeholder is the component's name, as written.",
        }),
      // A name and version, as the image lists them: nothing to translate.
      advisoryImagePackage: (name: string, version: string) =>
        `${name} ${version}`,
      advisoryImagePackageFixed: (
        name: string,
        version: string,
        fixedIn: string,
      ) =>
        t({
          id: "package-detail.advisories.image-package-fixed",
          message: `${{ name }} ${{ version }}, fixed in ${{ fixedIn }}`,
          comment:
            "Under an image advisory's title: a package inside the image it affects, and the newer release that fixes it. The placeholders are the package name, its version in the image and the fixed version.",
        }),
      advisoryAffects: (packages: string) =>
        t({
          id: "package-detail.advisories.affects",
          message: `Affects ${{ packages }}`,
          comment:
            "Under an image advisory's title: the packages inside the image it affects, already joined into a list.",
        }),
      imageSbomPending: t({
        id: "package-detail.image.sbom-pending",
        message:
          "This image's SBOM is still being generated. Its packages are checked against advisory data once it's ready.",
        comment:
          "Advisories panel of a container image whose software bill of materials (SBOM) is not ready yet.",
      }),
      imageQueued: t({
        id: "package-detail.image.queued",
        message:
          "This image's packages are queued to be checked against advisory data.",
        comment:
          "Advisories panel of a container image whose SBOM is ready but whose packages have not been checked yet.",
      }),
      imageNoSbom: t({
        id: "package-detail.image.no-sbom",
        message:
          "No SBOM was generated for this image, so its packages haven't been checked. That doesn't mean it has no vulnerabilities.",
        comment:
          "Advisories panel of a container image with no software bill of materials (SBOM), so nothing is known about its packages.",
      }),
      imageSbomFailed: t({
        id: "package-detail.image.sbom-failed",
        message:
          "This image's SBOM couldn't be generated, so its packages haven't been checked. That doesn't mean it has no vulnerabilities.",
        comment:
          "Advisories panel of a container image whose software bill of materials (SBOM) failed to generate.",
      }),
      imageStale: t({
        id: "package-detail.image.stale",
        message:
          "The advisory data changed since this image was checked. It's being checked again; these are the last results.",
        comment:
          "Note above a container image's advisories while it is re-checked after the advisory data changed.",
      }),
      imageNotChecked: t({
        id: "package-detail.image.not-checked",
        message: "Packages not checked",
        comment:
          "Heading, under a container image's advisories, of the packages inside it that were not checked against advisory data. Followed by their count.",
      }),
      imageShowPackages: t({
        id: "package-detail.image.show-packages",
        message: "Show packages",
        comment:
          "Button that lists, under each reason, the packages of a container image that were not checked.",
      }),
      imageHidePackages: t({
        id: "package-detail.image.hide-packages",
        message: "Hide packages",
        comment:
          "Button that hides the lists of packages of a container image that were not checked.",
      }),
      imageNotCheckedReason: (code: string, count: number) => {
        switch (code) {
          case "awaiting":
            return t({
              id: "package-detail.image.reason-awaiting",
              message: plural(count, {
                one: "# package waits for its advisory data to finish syncing",
                other:
                  "# packages wait for their advisory data to finish syncing",
              }),
              comment:
                "Group of a container image's packages not checked yet because the advisory data for their distribution is still being downloaded.",
            });
          case "covered_by_os_package":
            return t({
              id: "package-detail.image.reason-covered-by-os-package",
              message: plural(count, {
                one: "# package installed by an operating system package, which is checked instead",
                other:
                  "# packages installed by operating system packages, which are checked instead",
              }),
              comment:
                "Group of a container image's language packages (for example a Python library) that a distribution package installed; the distribution package is checked against its own advisories instead.",
            });
          case "no_advisory_source":
            return t({
              id: "package-detail.image.reason-no-advisory-source",
              message: plural(count, {
                one: "# package from a source with no advisory data",
                other: "# packages from sources with no advisory data",
              }),
              comment:
                "Group of a container image's packages whose distribution or package type publishes no advisories Kurra reads, for example Amazon Linux.",
            });
          case "unmatchable":
            return t({
              id: "package-detail.image.reason-unmatchable",
              message: plural(count, {
                one: "# package whose advisories can't be matched reliably",
                other: "# packages whose advisories can't be matched reliably",
              }),
              comment:
                "Group of a container image's packages whose advisory records exist but can't be matched to the installed packages correctly, for example Red Hat's.",
            });
          case "unknown_release":
            return t({
              id: "package-detail.image.reason-unknown-release",
              message: plural(count, {
                one: "# package from a release the advisory data doesn't cover",
                other:
                  "# packages from a release the advisory data doesn't cover",
              }),
              comment:
                "Group of a container image's packages from a distribution release with no advisory data, for example Debian unstable.",
            });
          case "generic_binary":
            return t({
              id: "package-detail.image.reason-generic-binary",
              message: plural(count, {
                one: "# program found by its files, not installed by a package manager",
                other:
                  "# programs found by their files, not installed by a package manager",
              }),
              comment:
                "Group of a container image's programs, for example a Node.js or Python build, found by their files rather than a package manager, so no advisory names them.",
            });
          case "unparseable_version":
            return t({
              id: "package-detail.image.reason-unparseable-version",
              message: plural(count, {
                one: "# package with a version that can't be compared",
                other: "# packages with a version that can't be compared",
              }),
              comment:
                "Group of a container image's packages with a missing or unreadable version.",
            });
          default:
            return t({
              id: "package-detail.image.reason-other",
              message: plural(count, {
                one: "# package that can't be identified",
                other: "# packages that can't be identified",
              }),
              comment:
                "Group of a container image's packages whose identifier can't be read, or not checked for another reason.",
            });
        }
      },
      advisoriesBySeverity: t({
        id: "package-detail.advisories.by-severity",
        message: "Show advisories by severity",
        comment:
          "Accessible name of the control in the advisories panel's heading that shows all advisories or only those of one severity. Each option shows its count.",
      }),
      advisoriesAllSeverities: t({
        id: "package-detail.advisories.all-severities",
        message: "All",
        comment:
          "Option of the severity filter in the advisories panel's heading: show advisories of every severity. Followed by the total count.",
      }),
      advisoriesFixable: (fixable: number, packages: number) => {
        const n = format.number(fixable);
        return t({
          id: "package-detail.advisories.fixable",
          message: `${{ n }} of ${plural(packages, {
            one: "# affected package has a fix",
            other: "# affected packages have a fix",
          })}`,
          comment:
            "In a container image's advisories panel: how many of the image's affected packages have a fixed release, for example 49 of 51 affected packages have a fix.",
        });
      },
      advisoriesFilters: t({
        id: "package-detail.advisories.filters",
        message: "Advisory filters",
        comment:
          "Accessible name of the list of filters applied to a container image's advisories panel, for example the layer one.",
      }),
      advisoriesLayerFilter: (step: number) =>
        t({
          id: "package-detail.advisories.layer-filter",
          message: `Layer of step ${{ step: format.number(step) }}`,
          comment:
            "Removable filter in a container image's advisories panel: only the advisories that affect a package in the layer one step of the Layers table made are shown. The number is the step's position.",
        }),
      advisoryConfidence: (confidence: "low" | "medium") =>
        confidence === "low"
          ? t({
              id: "package-detail.advisories.confidence-low",
              message: "Low-confidence match",
              comment:
                "Under an advisory's title: the advisory's source is not sure the advisory applies to this package.",
            })
          : t({
              id: "package-detail.advisories.confidence-medium",
              message: "Medium-confidence match",
              comment:
                "Under an advisory's title: the advisory's source is fairly, not fully, sure the advisory applies to this package.",
            }),
      sigPanel: t({
        id: "package-detail.signature.panel",
        message: "Signature verification",
        comment: "Heading of the panel about verified GPG signatures.",
      }),
      sigName: t({
        id: "package-detail.signature.name",
        message: "Signature verification",
        comment: "Name of the Trust row about signature verification.",
      }),
      sigNone: t({
        id: "package-detail.signature.none",
        message: "Kurra didn't verify a signature for this package.",
        comment: "Shown in the Trust section when no signature was verified.",
      }),
      sigHomebrewAttestation: t({
        id: "package-detail.signature.homebrew-attestation",
        message:
          "Kurra doesn't check this bottle's GitHub build attestation. brew checks it itself when HOMEBREW_VERIFY_ATTESTATIONS=1 is set, including for bottles served through Kurra.",
        comment:
          "Shown in the Trust section of a Homebrew bottle. brew and HOMEBREW_VERIFY_ATTESTATIONS=1 stay as written: a command and an environment variable.",
      }),
      sigKeyName: t({
        id: "package-detail.signature.key-name",
        message: "Name",
        comment: "Label of the name on a signing key.",
      }),
      sigKeyEmail: t({
        id: "package-detail.signature.key-email",
        message: "Email",
        comment: "Label of the email address on a signing key.",
      }),
      sigKeyId: t({
        id: "package-detail.signature.key-id",
        message: "Key ID",
        comment: "Label of the identifier of a signing key.",
      }),
      sigKeyFingerprint: t({
        id: "package-detail.signature.key-fingerprint",
        message: "Fingerprint",
        comment: "Label of the fingerprint of a signing key.",
      }),
      sigKeyFingerprintNoun: t({
        id: "package-detail.signature.key-fingerprint-noun",
        message: "key fingerprint",
        comment:
          "Lowercase name of a signing key fingerprint, used after Copy.",
      }),
      sigKeyCreated: t({
        id: "package-detail.signature.key-created",
        message: "Created",
        comment: "Label of the date a signing key was created.",
      }),
      sigKeyExpires: t({
        id: "package-detail.signature.key-expires",
        message: "Expires",
        comment: "Label of the date a signing key expires.",
      }),
      sigNever: t({
        id: "package-detail.signature.never",
        message: "Never",
        comment: "Value of Expires for a signing key that doesn't expire.",
      }),
      sigFiles: t({
        id: "package-detail.signature.files",
        message: "Verification files",
        comment:
          "Accessible name of the list of the checksum and signature files used to verify a Terraform provider.",
      }),

      // Trust
      trustPanel: t({
        id: "package-detail.trust.panel",
        message: "Trust",
        comment:
          "Heading of the panel listing the checks behind this version's decision.",
      }),
      decisionName: t({
        id: "package-detail.trust.decision-name",
        message: "Decision",
        comment:
          "Name of the row showing the recorded decision (blocked) and its reason.",
      }),
      kindManual: t({
        id: "package-detail.trust.kind-manual",
        message: "Manual decision",
        comment: "Chip: a person set this decision.",
      }),
      skipped: t({
        id: "package-detail.trust.skipped",
        message: "Skipped",
        comment:
          "Pill on a Trust check that did not run or had nothing to decide, for example no policy is set. Not a pass or a fail.",
      }),
      kindAutomatic: t({
        id: "package-detail.trust.kind-automatic",
        message: "Automatic decision",
        comment: "Chip: Kurra's rules reached this decision.",
      }),
      reasonRecorded: t({
        id: "package-detail.trust.reason-recorded",
        message: "Recorded reason",
        comment: "Hidden label read before the reason of a decision.",
      }),
      noReason: t({
        id: "package-detail.trust.no-reason-block",
        message: "Blocked. No reason was recorded.",
        comment: "Reason text for a blocked version with no recorded reason.",
      }),
      maName: t({
        id: "package-detail.trust.ma-name",
        message: "Minimum release age",
        comment:
          "Name of the row about the policy that refuses a version until it has been published for a number of days.",
      }),
      maAllowed: t({
        id: "package-detail.trust.ma-allowed",
        message: "This version is old enough for the policy.",
        comment:
          "Shown when a version meets the minimum release age and the server gave no explanation.",
      }),
      maWaived: (why: string) =>
        t({
          id: "package-detail.trust.ma-waived",
          message: `Waived: ${{ why }}`,
          comment:
            "Shown when a version that is too new is allowed anyway. The placeholder is the reason the server recorded for the waiver.",
        }),
      maBlockedFallback: t({
        id: "package-detail.trust.ma-blocked-fallback",
        message: "This version is too new for the minimum release age policy.",
        comment:
          "Shown when a version is blocked by the minimum release age and the server gave no explanation.",
      }),
      maUnknownBlocks: t({
        id: "package-detail.trust.ma-unknown-blocks",
        message:
          "The upstream gave no publish time for this version, and the policy blocks versions of unknown age.",
        comment:
          "Shown when the release time is unknown and the policy refuses such versions.",
      }),
      maUnknownAllows: t({
        id: "package-detail.trust.ma-unknown-allows",
        message:
          "The upstream gave no publish time for this version. The policy still allows it.",
        comment:
          "Shown when the release time is unknown and the policy lets such versions through.",
      }),
      maNoPolicy: t({
        id: "package-detail.trust.ma-no-policy",
        message: "No minimum release age is configured.",
        comment:
          "Shown when the organization has the feature but has set no minimum age.",
      }),
      maNotApplicable: t({
        id: "package-detail.trust.ma-not-applicable",
        message:
          "This ecosystem does not publish a trustworthy release time, so the policy cannot apply.",
        comment:
          "Shown when the ecosystem has no reliable publish time (for example container images or Debian packages).",
      }),
      maBackdatable: t({
        id: "package-detail.trust.ma-backdatable",
        message:
          "The time this registry reports is set by the publisher and can be backdated.",
        comment:
          "Extra sentence for Go modules and Composer packages, whose release time is not verified by the registry.",
      }),
      maError: t({
        id: "package-detail.trust.ma-error",
        message: "The release age is temporarily unavailable.",
        comment: "Shown when the release age check failed to run.",
      }),
      rsName: t({
        id: "package-detail.trust.rs-name",
        message: "Registry signature",
        comment:
          "Name of the Trust row about the signature the upstream registry publishes for a version, which Kurra checks against the registry's published keys. Not a signature by the package's author.",
      }),
      rsVerified: t({
        id: "package-detail.trust.rs-verified",
        message:
          "The signature the registry published for this version was verified.",
        comment:
          "Shown when the registry's signature for a version checked out against the registry's published key.",
      }),
      rsUnsigned: t({
        id: "package-detail.trust.rs-unsigned",
        message: "The registry published no signature for this version.",
        comment:
          "Shown when the upstream registry attached no signature to a version.",
      }),
      rsInvalid: t({
        id: "package-detail.trust.rs-invalid",
        message:
          "The signature the registry published for this version does not verify.",
        comment:
          "Shown when a version has a registry signature that did not check out against the registry's published keys.",
      }),
      rsUnverifiable: t({
        id: "package-detail.trust.rs-unverifiable",
        message: "Kurra couldn't verify this version's signature.",
        comment:
          "Shown when the signature could not be judged. The reason, such as the registry's keys being unreachable or no key being registered on the mirror, follows on its own line.",
      }),
      rsNotApplicable: t({
        id: "package-detail.trust.rs-not-applicable",
        message:
          "This registry publishes no signing keys, so there is nothing to verify.",
        comment:
          "Shown for a private registry that does not sign its metadata.",
      }),
      rsNotRecorded: t({
        id: "package-detail.trust.rs-not-recorded",
        message:
          "This version was cached before registry signatures were verified.",
        comment:
          "Shown when no signature check was recorded for a cached version, because it was cached before Kurra checked them.",
      }),
      rsNotRecordedPending: t({
        id: "package-detail.trust.rs-not-recorded-pending",
        message:
          "This version was cached before registry signatures were verified. Kurra checks it the next time it is pulled.",
        comment:
          "Shown when no signature check was recorded for a cached version and the policy will make one on its next pull.",
      }),
      rsError: t({
        id: "package-detail.trust.rs-error",
        message: "The upstream verification status is temporarily unavailable.",
        comment:
          "Shown when the status of checking a version against what its upstream publishes (a signature or a checksum) failed to load.",
      }),
      rsBadgeVerified: t({
        id: "package-detail.trust.rs-badge-verified",
        message: "Verified",
        comment: "Badge: the registry's signature for this version verified.",
      }),
      rsBadgeUnsigned: t({
        id: "package-detail.trust.rs-badge-unsigned",
        message: "Unsigned",
        comment: "Badge: the registry published no signature for this version.",
      }),
      rsBadgeInvalid: t({
        id: "package-detail.trust.rs-badge-invalid",
        message: "Invalid",
        comment:
          "Badge: the registry's signature for this version did not verify.",
      }),
      rsBadgeUnverified: t({
        id: "package-detail.trust.rs-badge-unverified",
        message: "Unverified",
        comment:
          "Badge: the registry's signature for this version could not be checked.",
      }),
      rsBadgeNotChecked: t({
        id: "package-detail.trust.rs-badge-not-checked",
        message: "Not checked",
        comment:
          "Badge: no signature check was recorded for this cached version.",
      }),
      hsName: t({
        id: "package-detail.trust.hs-name",
        message: "Signature at publish",
        comment:
          "Name of the Trust row about the signature of a file published to a hosted registry, which Kurra checked against the keys registered on that registry when the file was published.",
      }),
      hsVerified: t({
        id: "package-detail.trust.hs-verified",
        message:
          "The signature this file carries was verified against a signing key registered on this registry when it was published. The key is listed below.",
        comment:
          "Shown for a file published to a hosted registry (a package that is signed itself, such as an RPM or an Alpine package) whose signature checked out against a key registered on that registry. The key's id follows in its own box.",
      }),
      hsVerifiedMaven: t({
        id: "package-detail.trust.hs-verified-maven",
        message:
          "The .asc signature published with this file was verified against a signing key registered on this registry when it was published. The key is listed below.",
        comment:
          "Shown for a Maven file published to a hosted registry whose .asc signature checked out against a key registered on that registry. The key's id follows in its own box.",
      }),
      hsVerifiedHelm: t({
        id: "package-detail.trust.hs-verified-helm",
        message:
          "The provenance (.prov) file published with this chart was verified against a signing key registered on this registry when it was published. The key is listed below.",
        comment:
          "Shown for a Helm chart published to a hosted registry whose .prov provenance file checked out against a key registered on that registry. The key's id follows in its own box.",
      }),
      hsVerifiedTerraform: t({
        id: "package-detail.trust.hs-verified-terraform",
        message:
          "This file is listed in the version's SHA256SUMS, whose signature was verified against a signing key registered on this registry when it was published. The file has no signature of its own. The key is listed below.",
        comment:
          "Shown for a Terraform provider archive published to a hosted registry. The signature is over the SHA256SUMS file that lists the archive's checksum, not over the archive. The key's id follows in its own box.",
      }),
      hsUnsigned: t({
        id: "package-detail.trust.hs-unsigned",
        message: "This file was published without a signature.",
        comment:
          "Shown for a file published to a hosted registry that carried no signature.",
      }),
      hsInvalid: t({
        id: "package-detail.trust.hs-invalid",
        message:
          "This file's signature does not verify against the keys registered on this registry.",
        comment:
          "Shown for a file published to a hosted registry whose signature did not check out against the keys registered on that registry.",
      }),
      hsUnverifiable: t({
        id: "package-detail.trust.hs-unverifiable",
        message: "This file's signature could not be verified.",
        comment:
          "Shown for a file published to a hosted registry that carries a signature Kurra could not judge. The reason, such as no key being registered on the registry, follows on its own line.",
      }),
      hsNotRecorded: t({
        id: "package-detail.trust.hs-not-recorded",
        message:
          "No signature check was recorded for this file. It was published before Kurra kept the result.",
        comment:
          "Shown for a file published to a hosted registry that has no kept result of the signature check made when it was published.",
      }),
      rsKey: t({
        id: "package-detail.trust.rs-key",
        message: "Signing key",
        comment: "Label of the registry key that made a verified signature.",
      }),
      hsKeyLabel: t({
        id: "package-detail.trust.hs-key-label",
        message: "Key label",
        comment:
          "Label of the name the tenant gave the signing key that verified a file.",
      }),
      hsKeyFingerprint: t({
        id: "package-detail.trust.hs-key-fingerprint",
        message: "Fingerprint",
        comment:
          "Label of the fingerprint of the signing key that verified a file.",
      }),
      hsKeyRevoked: t({
        id: "package-detail.trust.hs-key-revoked",
        message:
          "This key has been revoked since. The result above is the one from when the file was published.",
        comment:
          "Shown under a verified hosted file whose signing key was revoked after the file was published.",
      }),
      hsKeyView: (name: string) =>
        t({
          id: "package-detail.trust.hs-key-view",
          message: `View ${{ name }} on the registry`,
          comment:
            "Link from a verified hosted file to its signing key on the registry. The placeholder is the key's name.",
        }),
      rsPolicyRequire: t({
        id: "package-detail.trust.rs-policy-require",
        message:
          "Versions that are not verified against their upstream are blocked.",
        comment:
          "Sentence about the policy, after the result in the upstream verification row (a signature or a checksum), when the policy refuses versions that could not be verified.",
      }),
      rsPolicyWarn: t({
        id: "package-detail.trust.rs-policy-warn",
        message:
          "Versions that are not verified against their upstream are allowed, with a warning in the log.",
        comment:
          "Sentence about the policy, after the result in the upstream verification row, when the policy only warns about versions that could not be verified.",
      }),
      rsPolicyOff: t({
        id: "package-detail.trust.rs-policy-off",
        message:
          "Upstream verification is checked but not required by your organization or tenant policy.",
        comment:
          "Sentence about the policy, after the result in the upstream verification row, when the policy is off. The effective policy combines the organization's settings with the tenant's own, and neither requires it. A tenant is a business unit within an organization.",
      }),
      atPolicyRequire: t({
        id: "package-detail.trust.at-policy-require",
        message:
          "Versions whose build attestation is missing where one is required, does not verify, or names a publisher that is not allowed are blocked.",
        comment:
          "Sentence about the policy, after the result in the build attestation row, when the policy refuses versions it cannot accept.",
      }),
      atPolicyWarn: t({
        id: "package-detail.trust.at-policy-warn",
        message:
          "Versions whose build attestation is not accepted are allowed, with a warning in the log.",
        comment:
          "Sentence about the policy, after the result in the build attestation row, when the policy only warns about versions it cannot accept.",
      }),
      atPolicyOff: t({
        id: "package-detail.trust.at-policy-off",
        message:
          "Build attestations are checked but not required by your organization or tenant policy.",
        comment:
          "Sentence about the policy, after the result in the build attestation row, when the policy is off. The effective policy combines the organization's settings with the tenant's own, and neither requires it. A tenant is a business unit within an organization.",
      }),
      lockedAttestations: t({
        id: "package-detail.trust.locked-attestations",
        message: "Enforcing build attestations requires the Enterprise plan.",
        comment:
          "Shown under the build attestation row when the plan doesn't include enforcing it. Enterprise is a plan name.",
      }),
      lockedRegistrySignatures: t({
        id: "package-detail.trust.locked-registry-signatures",
        message:
          "Enforcing upstream verification requires the Enterprise plan.",
        comment:
          "Shown under the upstream verification row when the plan doesn't include enforcing it. Enterprise is a plan name.",
      }),
      cdName: t({
        id: "package-detail.trust.cd-name",
        message: "Checksum database",
        comment:
          "Name of the Trust row about comparing a downloaded file's hash with a public, signed log of every version's hash (the Go checksum database).",
      }),
      cdVerified: t({
        id: "package-detail.trust.cd-verified",
        message: "Matches the public checksum database.",
        comment:
          "Shown when a file's hash matched the one recorded in the checksum database.",
      }),
      cdInvalid: t({
        id: "package-detail.trust.cd-invalid",
        message: "Doesn't match the public checksum database.",
        comment:
          "Shown when a file's hash did not match the checksum database, or the database failed its own checks. A serious warning.",
      }),
      cdUnverifiable: t({
        id: "package-detail.trust.cd-unverifiable",
        message: "Couldn't be checked against the public checksum database.",
        comment:
          "Shown when the checksum database could not be asked, or has no record of this version.",
      }),
      cdNotApplicable: t({
        id: "package-detail.trust.cd-not-applicable",
        message: "Not listed in a public checksum database.",
        comment:
          "Shown for a private module registry, whose modules the public checksum database does not list.",
      }),
      cdNotRecorded: t({
        id: "package-detail.trust.cd-not-recorded",
        message: "Cached before it was checked against the checksum database.",
        comment:
          "Shown when no checksum check was recorded for a cached file, because it was cached before Kurra made them.",
      }),
      cdNotRecordedPending: t({
        id: "package-detail.trust.cd-not-recorded-pending",
        message:
          "Cached before it was checked against the checksum database. It is checked on its next pull.",
        comment:
          "Shown when no checksum check was recorded for a cached file and the policy will make one on its next pull.",
      }),
      cdBadgeMismatch: t({
        id: "package-detail.trust.cd-badge-mismatch",
        message: "Mismatch",
        comment: "Badge: the file's hash does not match the checksum database.",
      }),
      atName: t({
        id: "package-detail.trust.at-name",
        message: "Publisher attestation",
        comment:
          "Name of the Trust row about a signed statement, published with a file, saying which project and build workflow produced it.",
      }),
      atVerified: t({
        id: "package-detail.trust.at-verified",
        message:
          "A signed attestation shows this exact file was built and published by its publisher.",
        comment:
          "Shown when a file's attestation verified. The details of the build are in the Provenance panel.",
      }),
      atUnsigned: t({
        id: "package-detail.trust.at-unsigned",
        message: "The publisher attached no attestation to this version.",
        comment:
          "Shown when the registry holds no signed statement about who built a file.",
      }),
      atInvalid: t({
        id: "package-detail.trust.at-invalid",
        message:
          "The attestation published for this file does not verify. The file is not what the publisher attested.",
        comment:
          "Shown when a file's attestation did not check out for the bytes Kurra holds. A serious warning.",
      }),
      atUnverifiable: t({
        id: "package-detail.trust.at-unverifiable",
        message: "Kurra couldn't check this file's attestation.",
        comment:
          "Shown when the attestation could not be judged. The reason, such as the registry being unreachable, follows on its own line.",
      }),
      atNotApplicable: t({
        id: "package-detail.trust.at-not-applicable",
        message:
          "This registry is not one that publishes attestations Kurra can check.",
        comment:
          "Shown for a private registry, which is not asked for attestations.",
      }),
      atNotRecorded: t({
        id: "package-detail.trust.at-not-recorded",
        message: "This file was cached before its attestation was checked.",
        comment:
          "Shown when no attestation check was recorded for a cached file, because it was cached before Kurra made them.",
      }),
      atNotRecordedPending: t({
        id: "package-detail.trust.at-not-recorded-pending",
        message:
          "This file was cached before its attestation was checked. Kurra checks it the next time it is pulled.",
        comment:
          "Shown when no attestation check was recorded for a cached file and the policy will make one on its next pull.",
      }),
      atBadgeUnattested: t({
        id: "package-detail.trust.at-badge-unattested",
        message: "No attestation",
        comment: "Badge: the publisher attached no attestation to the file.",
      }),
      repName: t({
        id: "package-detail.trust.rep-name",
        message: "Reputation check",
        comment:
          "Name of the row about the check for names that look like a popular package.",
      }),
      repClear: t({
        id: "package-detail.trust.rep-clear",
        message:
          "This package doesn't show strong signs of a typosquatting attempt.",
        comment:
          "Result of the reputation check when its name heuristics found no strong sign that the package imitates a popular one. Typosquatting is publishing a package under a name that is a small typo of a well-known one.",
      }),
      repSuspicious: t({
        id: "package-detail.trust.rep-suspicious",
        message:
          "Suspicious. The name resembles a well-known package, so clients are served it with a warning.",
        comment:
          "Result of the reputation check. Suspicious is the name of the outcome that serves the package with a warning instead of blocking it.",
      }),
      repMalicious: t({
        id: "package-detail.trust.rep-malicious",
        message: "Malicious. The name closely matches a well-known package.",
        comment:
          "Result of the reputation check. Malicious is the name of the outcome that blocks.",
      }),
      repError: t({
        id: "package-detail.trust.rep-error",
        message:
          "The reputation check couldn't run, so Kurra doesn't know whether this name resembles a well-known package.",
        comment: "Shown when the reputation check failed to run.",
      }),
      repNoData: t({
        id: "package-detail.trust.rep-no-data",
        message:
          "Not checked. Kurra has no list of popular packages for this ecosystem to compare the name with.",
        comment:
          "Shown when the reputation check has no list of popular package names for the package's ecosystem, so the name was not compared with anything.",
      }),
      repNotAvailable: t({
        id: "package-detail.trust.rep-not-available",
        message: "No reputation check ran for this package.",
        comment: "Shown when no reputation check is available for the package.",
      }),
      aqName: t({
        id: "package-detail.trust.aq-name",
        message: "Advisory check",
        comment:
          "Name of the row about the automatic decision from published advisories.",
      }),
      aqDescription: t({
        id: "package-detail.trust.aq-description",
        message:
          "Compares published advisory data with this tenant's severity thresholds.",
        comment:
          "Description of the advisory check row. Tenant is a business unit within an organization.",
      }),
      aqClear: t({
        id: "package-detail.trust.aq-clear",
        message:
          "No advisory for this version reaches this tenant's severity thresholds.",
        comment: "Result of the advisory check when it didn't block.",
      }),
      aqOverridden: t({
        id: "package-detail.trust.aq-overridden",
        message:
          "A manual decision applies, so this check doesn't change the outcome.",
        comment:
          "Shown on the advisory check row when a person's decision takes priority.",
      }),
      decisionByAdvisories: (count: number, breakdown: string) =>
        t({
          id: "package-detail.trust.decision-by-advisories",
          message: `${plural(count, {
            one: "Blocked by # matching advisory:",
            other: "Blocked by # matching advisories:",
          })} ${{ breakdown }}.`,
          comment:
            "Summary of why a version was blocked automatically, when many advisories matched. The number is how many advisories matched this tenant's severity thresholds. The placeholder is the count for each severity, for example 8 critical and 3 high.",
        }),
      aqLevelCount: (level: SeverityLevel, count: number) => {
        const n = format.number(count);
        switch (level) {
          case "critical":
            return t({
              id: "package-detail.advisories.level-critical",
              message: `${{ count: n }} critical`,
              comment:
                "How many advisories have the highest severity, in a list such as 8 critical and 3 high. The placeholder is a number.",
            });
          case "high":
            return t({
              id: "package-detail.advisories.level-high",
              message: `${{ count: n }} high`,
              comment:
                "How many advisories have high severity, in a list such as 8 critical and 3 high. The placeholder is a number.",
            });
          case "moderate":
            return t({
              id: "package-detail.advisories.level-moderate",
              message: `${{ count: n }} moderate`,
              comment:
                "How many advisories have moderate severity, in a list such as 2 high and 4 moderate. The placeholder is a number.",
            });
          case "low":
            return t({
              id: "package-detail.advisories.level-low",
              message: `${{ count: n }} low`,
              comment:
                "How many advisories have low severity, in a list such as 4 moderate and 1 low. The placeholder is a number.",
            });
          case "info":
            return t({
              id: "package-detail.advisories.level-info",
              message: `${{ count: n }} informational`,
              comment:
                "How many advisories are informational only, the lowest severity, in a list such as 1 low and 2 informational. The placeholder is a number.",
            });
          default:
            return t({
              id: "package-detail.advisories.level-unknown",
              message: `${{ count: n }} of unknown severity`,
              comment:
                "How many advisories have no severity the source gave, in a list such as 8 critical and 1 of unknown severity. The placeholder is a number.",
            });
        }
      },
      aqMatchedDescription: (count: number) =>
        t({
          id: "package-detail.trust.aq-matched-description",
          message: `${plural(count, {
            one: "# advisory reaches this tenant's severity thresholds.",
            other: "# advisories reach this tenant's severity thresholds.",
          })}`,
          comment:
            "Description of the advisory check row when advisories matched, in place of the general description. The number is how many advisories matched. Tenant is a business unit within an organization.",
        }),
      aqMostSevere: t({
        id: "package-detail.trust.aq-most-severe",
        message: "Most severe",
        comment:
          "Label before a short list of advisory IDs, the most severe ones of those that matched.",
      }),
      aqMoreInPanel: (count: number) =>
        t({
          id: "package-detail.trust.aq-more-in-panel",
          message: `and ${{ count: format.number(count) }} more in Advisories`,
          comment:
            "Link after a short list of advisory IDs. It goes to the Advisories panel, which lists every matching advisory. The number is how many IDs were left out.",
        }),
      aqNotEvaluated: t({
        id: "package-detail.trust.aq-not-evaluated",
        message: "Kurra hasn't evaluated this exact version yet.",
        comment:
          "Shown when the advisory check has no result for this version and the page can't tell why.",
      }),
      aqOff: t({
        id: "package-detail.trust.aq-off",
        message:
          "Advisory blocking is off for this tenant, so Kurra doesn't check versions against severity thresholds.",
        comment:
          "Shown on the advisory check row when the tenant's policy turns advisory blocking off. Tenant is a business unit within an organization.",
      }),
      aqPending: t({
        id: "package-detail.trust.aq-pending",
        message:
          "Not checked yet. Kurra checks cached versions on a regular pass, and this version was cached after the last one.",
        comment:
          "Shown on the advisory check row when advisory blocking is on but this version has no result yet.",
      }),
      aqKnownAdvisories: (count: number) =>
        t({
          id: "package-detail.trust.aq-known-advisories",
          message: plural(count, {
            one: "# known advisory affects this version.",
            other: "# known advisories affect this version.",
          }),
          comment:
            "Shown on the advisory check row when the check was skipped but the version has advisories, so a skipped check doesn't read as safe. A link to the Advisories panel follows.",
        }),
      aqSeeAdvisories: t({
        id: "package-detail.trust.aq-see-advisories",
        message: "See Advisories",
        comment:
          "Link after the known advisory count. It goes to the Advisories panel of the same page.",
      }),
      provName: t({
        id: "package-detail.trust.prov-name",
        message: "Build provenance",
        comment:
          "Name of the row about the verified record of how the package was built.",
      }),
      provKind: t({
        id: "package-detail.trust.prov-kind",
        message: "SLSA and in-toto",
        comment:
          "Chip naming the two standards a provenance record can follow. Don't translate the names.",
      }),
      provNone: t({
        id: "package-detail.trust.prov-none",
        message: "No provenance has been supplied for this version.",
        comment: "Shown when no provenance bundle exists for the version.",
      }),
      provFailed: t({
        id: "package-detail.trust.prov-failed",
        message: "Provenance verification failed.",
        comment: "Shown when a supplied provenance bundle didn't verify.",
      }),
      provClaimedIntro: t({
        id: "package-detail.trust.prov-claimed-intro",
        message: "The bundle states this identity, which Kurra didn't verify.",
        comment:
          "Shown above the identity that a provenance bundle stated about itself when it didn't verify. Kurra didn't confirm it, so it must not read as a verified fact.",
      }),
      provVerifiedBuild: (repo: string) =>
        t({
          id: "package-detail.trust.prov-verified-build",
          message: `Provenance verified for a build from ${{ repo }}.`,
          comment:
            "Shown when provenance verified. The placeholder is the source repository.",
        }),
      provVerifiedPlain: t({
        id: "package-detail.trust.prov-verified-plain",
        message: "Provenance verified.",
        comment:
          "Shown when provenance verified and no source repository is recorded.",
      }),
      provBadgeVerified: t({
        id: "package-detail.trust.prov-badge-verified",
        message: "Verified",
        comment: "Badge: provenance verified.",
      }),
      provBadgeFailed: t({
        id: "package-detail.trust.prov-badge-failed",
        message: "Failed",
        comment: "Badge: provenance verification failed.",
      }),
      provBuilder: t({
        id: "package-detail.trust.prov-builder",
        message: "Builder",
        comment: "Label of the identity of the system that built the package.",
      }),
      provRef: t({
        id: "package-detail.trust.prov-ref",
        message: "Source ref",
        comment:
          "Label of the source control reference, such as a branch or tag, the package was built from.",
      }),
      provWorkflow: t({
        id: "package-detail.trust.prov-workflow",
        message: "Workflow",
        comment: "Label of the build workflow file reference.",
      }),
      provTrustRoot: t({
        id: "package-detail.trust.prov-trust-root",
        message: "Trust root",
        comment:
          "Label of the root of trust the provenance was verified against.",
      }),
      provPanel: t({
        id: "package-detail.provenance.panel",
        message: "Provenance",
        comment:
          "Title of the panel about where and how a file was built, shown only when the file has a verified signed attestation.",
      }),
      provPanelIntro: t({
        id: "package-detail.provenance.intro",
        message:
          "Where and how this file was built, according to its signed attestation.",
        comment:
          "One line under the Provenance panel title. The attestation is a signed statement from the publisher.",
      }),
      provGroupSource: t({
        id: "package-detail.provenance.group-source",
        message: "Source",
        comment:
          "Heading of the facts about the source code a file was built from: repository, ref and commit.",
      }),
      provGroupBuild: t({
        id: "package-detail.provenance.group-build",
        message: "Build",
        comment:
          "Heading of the facts about the pipeline that built a file: platform, workflow, trigger and run.",
      }),
      provGroupAttestation: t({
        id: "package-detail.provenance.group-attestation",
        message: "Attestation",
        comment:
          "Heading of the facts about the signed statement itself: its type, when it was signed and its transparency log entry.",
      }),
      provStepSource: t({
        id: "package-detail.provenance.step-source",
        message: "The code that was built.",
        comment:
          "One line under the Source step of the Provenance panel, which is the first of three steps: source, build, attestation.",
      }),
      provStepBuild: t({
        id: "package-detail.provenance.step-build",
        message: "The pipeline that ran.",
        comment:
          "One line under the Build step of the Provenance panel, the second of three steps. The pipeline is the automated build.",
      }),
      provStepAttestation: t({
        id: "package-detail.provenance.step-attestation",
        message: "The signed record of it.",
        comment:
          "One line under the Attestation step of the Provenance panel, the third of three steps. It refers to the build above it.",
      }),
      provTermRepository: t({
        id: "package-detail.provenance.term-repository",
        message: "Repository",
        comment: "Label of the source code repository a file was built from.",
      }),
      provTermRef: t({
        id: "package-detail.provenance.term-ref",
        message: "Ref",
        comment:
          "Label of the branch or tag a file was built from, such as refs/tags/1.0.0. Ref is short for reference, as in git.",
      }),
      provTermCommit: t({
        id: "package-detail.provenance.term-commit",
        message: "Commit",
        comment:
          "Label of the exact source commit a file was built from, shown as a shortened hash.",
      }),
      provTermPlatform: t({
        id: "package-detail.provenance.term-platform",
        message: "Platform",
        comment:
          "Label of the build system that ran the pipeline, such as GitHub Actions.",
      }),
      provTermWorkflow: t({
        id: "package-detail.provenance.term-workflow",
        message: "Workflow",
        comment:
          "Label of the file in the repository that defines the build pipeline.",
      }),
      provTermTrigger: t({
        id: "package-detail.provenance.term-trigger",
        message: "Trigger",
        comment:
          "Label of the event that started the build, such as a push or a release. The value is shown as the platform names it.",
      }),
      provTermRunner: t({
        id: "package-detail.provenance.term-runner",
        message: "Runner",
        comment:
          "Label of where the build ran: on the platform's own machines or on machines the publisher runs.",
      }),
      provTermRun: t({
        id: "package-detail.provenance.term-run",
        message: "Build run",
        comment:
          "Label of the one execution of the pipeline that produced the file, with a link to its logs.",
      }),
      provTermType: t({
        id: "package-detail.provenance.term-type",
        message: "Type",
        comment:
          "Label of the kind of statement the attestation makes, such as a PyPI publish attestation.",
      }),
      provTermSigned: t({
        id: "package-detail.provenance.term-signed",
        message: "Signed",
        comment:
          "Label of when the transparency log recorded the attestation's signature.",
      }),
      provTermLog: t({
        id: "package-detail.provenance.term-log",
        message: "Transparency log",
        comment:
          "Label of the public, append-only log that records the signature, so it can be checked later.",
      }),
      provPlatformGithubActions: t({
        id: "package-detail.provenance.platform-github-actions",
        message: "GitHub Actions",
        comment: "Name of a build platform. Don't translate it.",
      }),
      provPlatformGitlab: t({
        id: "package-detail.provenance.platform-gitlab",
        message: "GitLab CI/CD",
        comment: "Name of a build platform. Don't translate it.",
      }),
      provRunnerGithubHosted: t({
        id: "package-detail.provenance.runner-github-hosted",
        message: "GitHub-hosted",
        comment:
          "Value: the build ran on machines GitHub provides, not on the publisher's own.",
      }),
      provRunnerSelfHosted: t({
        id: "package-detail.provenance.runner-self-hosted",
        message: "Self-hosted",
        comment:
          "Value: the build ran on machines the publisher runs, not on the platform's own.",
      }),
      provStatementPypiPublish: t({
        id: "package-detail.provenance.statement-pypi-publish",
        message: "PyPI publish attestation",
        comment:
          "Value: the kind of attestation PyPI publishers attach when they publish with a trusted publisher. PyPI is a name; don't translate it.",
      }),
      provStatementSlsa: (version: string) =>
        t({
          id: "package-detail.provenance.statement-slsa",
          message: `SLSA provenance v${{ version }}`,
          comment:
            "Value: the kind of attestation, a SLSA build provenance statement. The placeholder is its version, such as 1 or 0.2. SLSA is a standard's name; don't translate it.",
        }),
      provViewRun: t({
        id: "package-detail.provenance.view-run",
        message: "View build run",
        comment:
          "Link to the page of the pipeline run that built the file, on the build platform. It opens in a new tab.",
      }),
      provLogEntry: (index: string) =>
        t({
          id: "package-detail.provenance.log-entry",
          message: `Entry ${{ index }}`,
          comment:
            "Link to one record in the transparency log. The placeholder is the record's number, for example 1234567. It opens in a new tab.",
        }),
      provCopyCommit: t({
        id: "package-detail.provenance.copy-commit",
        message: "Copy commit hash",
        comment:
          "Accessible name of the button that copies a source commit's full hash.",
      }),
      lockedReputation: t({
        id: "package-detail.trust.locked-reputation",
        message: "Reputation checks require the Enterprise plan.",
        comment:
          "Shown on the reputation row when the plan doesn't include it. Enterprise is a plan name.",
      }),
      lockedAdvisory: t({
        id: "package-detail.trust.locked-advisory",
        message:
          "Automatic decisions from advisories require the Enterprise plan.",
        comment:
          "Shown on the advisory check row when the plan doesn't include it. Enterprise is a plan name.",
      }),
      lockedMinimumAge: t({
        id: "package-detail.trust.locked-minimum-age",
        message: "Minimum release age requires the Enterprise plan.",
        comment:
          "Shown on the minimum release age row when the plan doesn't include it. Enterprise is a plan name.",
      }),
      lockedProvenance: t({
        id: "package-detail.trust.locked-provenance",
        message: "Provenance verification requires the Enterprise plan.",
        comment:
          "Shown on the provenance row when the plan doesn't include it. Enterprise is a plan name.",
      }),
      viewPlans: t({
        id: "package-detail.trust.view-plans",
        message: "View plans",
        comment: "Link to the pricing page that lists the plans.",
      }),

      // Manual decision dialogs
      scopeVersion: t({
        id: "package-detail.decision.scope-version",
        message: "This version only",
        comment:
          "Scope shown in a decision dialog: the decision applies to one version.",
      }),
      scopePackage: t({
        id: "package-detail.decision.scope-package",
        message: "Every version of this package",
        comment:
          "Scope shown in a decision dialog: this ecosystem records no version, so the decision applies to every version.",
      }),
      reasonLabel: t({
        id: "package-detail.decision.reason-label",
        message: "Reason",
        comment: "Label of the optional field for why a decision was set.",
      }),
      reasonPlaceholder: t({
        id: "package-detail.decision.reason-placeholder",
        message: "Malware reported upstream",
        comment: "Example of a reason in the Reason field. Not an instruction.",
      }),
      homebrewSingleVersion: t({
        id: "package-detail.governance.homebrew-single-version",
        message:
          "brew installs only a formula's current version. Blocking it leaves nothing to install until a new version is out, and an exception for an older version helps only clients whose Homebrew metadata still names it.",
        comment:
          "Note in the block and exception dialogs for one version of a Homebrew formula. brew is a command and stays as written.",
      }),
      reasonHelp: t({
        id: "package-detail.decision.reason-help",
        message: "Kept with the decision, along with who set it and when.",
        comment: "Helper text under the Reason field.",
      }),
      cancel: t({
        id: "package-detail.decision.cancel",
        message: "Cancel",
        comment:
          "Button that closes a decision dialog without changing anything.",
      }),
      exceptionTitle: (scope: DecisionScope) =>
        scope === "package"
          ? t({
              id: "package-detail.decision.exception-title-package",
              message: "Add exception for package?",
              comment:
                "Title of the dialog that lets every version of a blocked package through.",
            })
          : t({
              id: "package-detail.decision.exception-title-version",
              message: "Add exception for version?",
              comment:
                "Title of the dialog that lets one blocked version through.",
            }),
      exceptionEffect: (subject: string) =>
        t({
          id: "package-detail.decision.exception-effect",
          message: `Clients can install ${{ subject }} even though a check blocks it. The exception covers every check and stays until you remove it.`,
          comment:
            "Consequence shown in the exception dialog. The placeholder is the package name, with the version when one is selected.",
        }),
      exceptionReasonHelp: t({
        id: "package-detail.decision.exception-reason-help",
        message:
          "Required. Kept with the exception, along with who added it and when.",
        comment: "Helper text under the Reason field of the exception dialog.",
      }),
      exceptionAction: t({
        id: "package-detail.decision.exception-action",
        message: "Add exception",
        comment: "Button that saves an exception to a block.",
      }),
      blockTitle: (scope: DecisionScope) =>
        scope === "package"
          ? t({
              id: "package-detail.decision.block-title-package",
              message: "Block package?",
              comment:
                "Title of the dialog that blocks every version of a package.",
            })
          : t({
              id: "package-detail.decision.block-title-version",
              message: "Block version?",
              comment: "Title of the dialog that blocks one version.",
            }),
      blockEffect: (subject: string) =>
        t({
          id: "package-detail.decision.block-effect",
          message: `Kurra will stop serving ${{ subject }} to clients. You can clear this decision later.`,
          comment:
            "Consequence shown in the block dialog. The placeholder is the package name, with the version when one is selected.",
        }),
      blockAction: (scope: DecisionScope) =>
        scope === "package"
          ? t({
              id: "package-detail.decision.block-action-package",
              message: "Block package",
              comment: "Button that blocks every version of a package.",
            })
          : t({
              id: "package-detail.decision.block-action-version",
              message: "Block version",
              comment: "Button that blocks one version.",
            }),
      clearTitle: t({
        id: "package-detail.decision.clear-title",
        message: "Clear manual decision?",
        comment: "Title of the dialog that removes a manual decision.",
      }),
      clearEffect: (subject: string) =>
        t({
          id: "package-detail.decision.clear-effect",
          message: `${{ subject }} goes back to Kurra's automatic rules, which can still block it.`,
          comment:
            "Consequence shown in the clear dialog. The placeholder is the package name, with the version when one is selected.",
        }),
      clearAction: t({
        id: "package-detail.decision.clear-action",
        message: "Clear decision",
        comment: "Button that removes a manual decision.",
      }),
      exceptionDone: t({
        id: "package-detail.decision.exception-saved",
        message: "Exception saved",
        comment: "Notification after an exception was added.",
      }),
      blockedDone: t({
        id: "package-detail.decision.blocked",
        message: "Block saved",
        comment: "Notification after a version or package was blocked.",
      }),
      clearedDone: t({
        id: "package-detail.decision.cleared",
        message: "Manual decision cleared",
        comment: "Notification after a manual decision was removed.",
      }),
      exceptionFailedTitle: (scope: DecisionScope) =>
        scope === "package"
          ? t({
              id: "package-detail.decision.exception-failed-package",
              message: "Couldn't add exception for package",
              comment:
                "Title of the error when adding an exception for a package failed.",
            })
          : t({
              id: "package-detail.decision.exception-failed-version",
              message: "Couldn't add exception for version",
              comment:
                "Title of the error when adding an exception for a version failed.",
            }),
      blockFailedTitle: (scope: DecisionScope) =>
        scope === "package"
          ? t({
              id: "package-detail.decision.block-failed-package",
              message: "Couldn't block package",
              comment: "Title of the error when blocking a package failed.",
            })
          : t({
              id: "package-detail.decision.block-failed-version",
              message: "Couldn't block version",
              comment: "Title of the error when blocking a version failed.",
            }),
      clearFailedTitle: t({
        id: "package-detail.decision.clear-failed",
        message: "Couldn't clear manual decision",
        comment: "Title of the error when removing a manual decision failed.",
      }),
    }),
    [t, format],
  );
}

export type PackageDetailMessages = ReturnType<typeof usePackageDetailMessages>;
