import type { ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { Table, type TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";
import { formatNumber } from "@/lib/i18n";

import type {
  ArtifactDetail,
  ArtifactSummary,
} from "../../lib/types-package-detail";
import {
  duplicatedRows,
  formatBytes,
  lastPathSegment,
  mavenClassifier,
  platformLabel,
  registryLabel,
  rowKey,
  selectionKey,
  parseSelectionKey,
} from "./format";
import type { RowDownload } from "./branches";
import { FLUSH_TABLE } from "./flush-table";
import {
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { HashCell, RowDownloadButton } from "./parts";
import type { PyPIRow, Selection } from "./use-package-detail";

export type FileDetailsQuery = { data?: ArtifactDetail; isLoading: boolean };
// "file" is any other ecosystem's files: the plain list of what a version has stored.
type Kind = "terraform" | "maven" | "go" | "pypi" | "file";

interface FileRow {
  id: string;
  row: ArtifactSummary;
  detail: FileDetailsQuery;
  pypi?: PyPIRow["parsed"];
}

function sha256Cell(r: FileRow, t: PackageDetailMessages): ReactNode {
  if (r.detail.isLoading)
    return <span className="text-small text-fg-muted">{t.loadingCell}</span>;
  const sha = r.detail.data?.checksums.sha256;
  if (!sha) return <span aria-label={t.noChecksum}>{EMPTY_VALUE}</span>;
  return (
    <HashCell value={sha} noun={t.sha256Of(lastPathSegment(r.row.path))} />
  );
}

// Signature check per row, from the same per-row lookup as the checksum. Narrowed on kind so a failed
// slsa_provenance row never renders as verified.
function verifiedCell(r: FileRow, t: PackageDetailMessages): ReactNode {
  if (r.detail.isLoading)
    return <span className="text-small text-fg-muted">{t.loadingCell}</span>;
  const att = r.detail.data?.attestations;
  if (att?.kind === "terraform_gpg_signature" && att.status === "verified") {
    return <Chip>{t.verified}</Chip>;
  }
  return <span className="text-fg-muted">{t.notVerified}</span>;
}

const size = (r: FileRow) => formatBytes(r.row.size_bytes);

// The per-row lookups load after the rows: a row still loading, or with no value, sorts last.
const shaValue = (r: FileRow) =>
  r.detail.isLoading ? null : (r.detail.data?.checksums.sha256 ?? null);

// Not verified before verified.
const verifiedValue = (r: FileRow) =>
  r.detail.isLoading
    ? null
    : r.detail.data?.attestations?.kind === "terraform_gpg_signature" &&
        r.detail.data.attestations.status === "verified"
      ? 1
      : 0;

function baseColumns(
  kind: Kind,
  t: PackageDetailMessages,
): readonly TableColumn<FileRow>[] {
  const sha = (r: FileRow) => sha256Cell(r, t);
  const sortBySize = {
    sortable: true,
    sortValue: (r: FileRow) => r.row.size_bytes,
  } as const;
  const sortBySha = { sortable: true, sortValue: shaValue } as const;
  switch (kind) {
    case "terraform":
      return [
        {
          id: "platform",
          header: t.colPlatform,
          identity: true,
          priority: 1,
          width: 144,
          mono: true,
          sortable: true,
          sortValue: (r) => platformLabel(r.row, t.unspecifiedPlatform),
          cell: (r) => platformLabel(r.row, t.unspecifiedPlatform),
        },
        {
          id: "filename",
          header: t.colFilename,
          priority: 3,
          mono: true,
          truncate: "middle",
          sortable: true,
          sortValue: (r) => lastPathSegment(r.row.path),
          cell: (r) => lastPathSegment(r.row.path),
        },
        {
          id: "size",
          header: t.colSize,
          priority: 1,
          width: 80,
          kind: "numeric",
          ...sortBySize,
          cell: size,
        },
        {
          id: "sha",
          header: t.colSha256,
          priority: 2,
          width: 152,
          ...sortBySha,
          cell: sha,
        },
        {
          id: "downloads",
          header: t.colServed,
          priority: 3,
          width: 88,
          kind: "numeric",
          sortable: true,
          sortValue: (r) => r.row.download_count,
          cell: (r) => formatNumber(r.row.download_count),
        },
        {
          id: "verified",
          header: t.colSignature,
          priority: 2,
          width: 112,
          sortable: true,
          sortValue: verifiedValue,
          cell: (r) => verifiedCell(r, t),
        },
      ];
    case "maven":
      return [
        {
          id: "file",
          header: t.colFile,
          identity: true,
          priority: 1,
          minWidth: 120,
          mono: true,
          truncate: "middle",
          sortable: true,
          sortValue: (r) => lastPathSegment(r.row.path),
          cell: (r) => lastPathSegment(r.row.path),
        },
        {
          id: "classifier",
          header: t.colClassifier,
          priority: 2,
          width: 128,
          sortable: true,
          sortValue: (r) => t.classifier(mavenClassifier(r.row.path)),
          cell: (r) => <Chip>{t.classifier(mavenClassifier(r.row.path))}</Chip>,
        },
        {
          id: "size",
          header: t.colSize,
          priority: 1,
          width: 80,
          kind: "numeric",
          ...sortBySize,
          cell: size,
        },
        {
          id: "sha",
          header: t.colSha256,
          priority: 2,
          width: 152,
          ...sortBySha,
          cell: sha,
        },
      ];
    case "go":
      return [
        {
          id: "file",
          header: t.colFile,
          identity: true,
          priority: 1,
          minWidth: 120,
          mono: true,
          truncate: "middle",
          sortable: true,
          sortValue: (r) => `${r.row.version}.${r.row.path}`,
          cell: (r) => `${r.row.version}.${r.row.path}`,
        },
        {
          id: "role",
          header: t.colRole,
          priority: 2,
          width: 176,
          sortable: true,
          sortValue: (r) => t.goRole(r.row.path),
          cell: (r) => t.goRole(r.row.path),
        },
        {
          id: "size",
          header: t.colSize,
          priority: 1,
          width: 80,
          kind: "numeric",
          ...sortBySize,
          cell: size,
        },
        {
          id: "sha",
          header: t.colSha256,
          priority: 2,
          width: 152,
          ...sortBySha,
          cell: sha,
        },
      ];
    case "file":
      return [
        {
          id: "file",
          header: t.colFile,
          identity: true,
          priority: 1,
          minWidth: 120,
          mono: true,
          truncate: "middle",
          sortable: true,
          sortValue: (r) => lastPathSegment(r.row.path),
          cell: (r) => lastPathSegment(r.row.path),
        },
        {
          id: "size",
          header: t.colSize,
          priority: 1,
          width: 80,
          kind: "numeric",
          ...sortBySize,
          cell: size,
        },
        {
          id: "sha",
          header: t.colSha256,
          priority: 2,
          width: 152,
          ...sortBySha,
          cell: sha,
        },
        {
          id: "downloads",
          header: t.colServed,
          priority: 3,
          width: 88,
          kind: "numeric",
          sortable: true,
          sortValue: (r) => r.row.download_count,
          cell: (r) => formatNumber(r.row.download_count),
        },
      ];
    default:
      return [
        {
          id: "file",
          header: t.colFile,
          identity: true,
          priority: 1,
          minWidth: 120,
          mono: true,
          truncate: "middle",
          sortable: true,
          sortValue: (r) => lastPathSegment(r.row.path),
          cell: (r) => lastPathSegment(r.row.path),
        },
        {
          id: "type",
          header: t.colType,
          priority: 2,
          width: 112,
          sortable: true,
          sortValue: (r) => t.pypiType(r.pypi?.type ?? "other"),
          cell: (r) => <Chip>{t.pypiType(r.pypi?.type ?? "other")}</Chip>,
        },
        {
          id: "tag",
          header: t.colTag,
          priority: 3,
          width: 160,
          mono: true,
          sortable: true,
          sortValue: (r) => r.pypi?.tag || null,
          cell: (r) => r.pypi?.tag || EMPTY_VALUE,
        },
        {
          id: "size",
          header: t.colSize,
          priority: 1,
          width: 80,
          kind: "numeric",
          ...sortBySize,
          cell: size,
        },
        {
          id: "sha",
          header: t.colSha256,
          priority: 2,
          width: 152,
          ...sortBySha,
          cell: sha,
        },
      ];
  }
}

// Every row downloads exactly its own file, whatever the row selection is.
function downloadColumn(
  dl: RowDownload,
  t: PackageDetailMessages,
): TableColumn<FileRow> {
  return {
    id: "download",
    header: t.colDownload,
    kind: "actions",
    priority: 1,
    cell: (r) => {
      const file = lastPathSegment(r.row.path);
      return (
        <RowDownloadButton
          file={file}
          loading={
            dl.pending?.version === r.row.version &&
            dl.pending.path === r.row.path &&
            dl.pending.storageKey === r.row.storage_key
          }
          onClick={() =>
            dl.onDownload(r.row.version, r.row.path, r.row.storage_key)
          }
        />
      );
    },
  };
}

// Only shown when two registries cached the same file: the rows then differ by registry alone.
function registryColumn(t: PackageDetailMessages): TableColumn<FileRow> {
  return {
    id: "registry",
    header: t.colRegistry,
    priority: 1,
    width: 144,
    truncate: "end",
    sortable: true,
    sortValue: (r) => registryLabel(r.row, t.unknownRegistry),
    cell: (r) => registryLabel(r.row, t.unknownRegistry),
  };
}

/**
 * The cached files of the selected version, all at once. Selecting a row (checkbox, Space or Enter) targets it for
 * Download and manual decisions, as the Version and Platform pickers do.
 */
export function FilesTable({
  kind,
  rows,
  details,
  pypiRows,
  selected,
  onSelect,
  caption,
  download,
}: {
  kind: Kind;
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  pypiRows?: PyPIRow[];
  selected?: Selection;
  onSelect: (version: string, path: string, storageKey?: string) => void;
  caption: string;
  download: RowDownload;
}) {
  const t = usePackageDetailMessages();
  const dups = duplicatedRows(rows);
  const columns = [
    ...baseColumns(kind, t),
    ...(dups.size > 0 ? [registryColumn(t)] : []),
    downloadColumn(download, t),
  ];
  const data: FileRow[] = rows.map((row, i) => ({
    id: rowKey(row, dups),
    row,
    detail: details[i] ?? { isLoading: true },
    pypi: pypiRows?.find((p) => p.path === row.path)?.parsed,
  }));
  const pick = (id: string) => {
    const next = parseSelectionKey(id);
    onSelect(next.version, next.path, next.storageKey);
  };
  return (
    <Table<FileRow>
      stickyHeader={false}
      clientSort
      className={FLUSH_TABLE}
      caption={caption}
      columns={columns}
      rows={data}
      getRowLabel={(r) => lastPathSegment(r.row.path)}
      selectionMode="single"
      selected={
        selected
          ? [selectionKey(selected.version, selected.path, selected.storageKey)]
          : []
      }
      onSelectedChange={(ids) => {
        const id = ids[0];
        if (id !== undefined) pick(id);
      }}
      onRowActivate={(r) => pick(r.id)}
    />
  );
}
