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
  formatBytes,
  goFileRole,
  lastPathSegment,
  mavenClassifier,
  platformLabel,
  selectionKey,
  parseSelectionKey,
} from "./format";
import type { RowDownload } from "./branches";
import { packageDetailMessages as t } from "./package-detail.messages";
import { HashCell, RowDownloadButton } from "./parts";
import type { PyPIRow, Selection } from "./use-package-detail";

export type FileDetailsQuery = { data?: ArtifactDetail; isLoading: boolean };
type Kind = "terraform" | "maven" | "go" | "pypi";

interface FileRow {
  id: string;
  row: ArtifactSummary;
  detail: FileDetailsQuery;
  pypi?: PyPIRow["parsed"];
}

const loading = (
  <span className="text-small text-fg-muted">{t.loadingCell}</span>
);

function sha256Cell(r: FileRow): ReactNode {
  if (r.detail.isLoading) return loading;
  const sha = r.detail.data?.checksums.sha256;
  if (!sha) return <span aria-label="none">{EMPTY_VALUE}</span>;
  return (
    <HashCell
      value={sha}
      noun={`${t.sha256} of ${lastPathSegment(r.row.path)}`}
    />
  );
}

// Signature check per row, from the same per-row lookup as the checksum. Narrowed on kind so a failed
// slsa_provenance row never renders as verified.
function verifiedCell(r: FileRow): ReactNode {
  if (r.detail.isLoading) return loading;
  const att = r.detail.data?.attestations;
  if (att?.kind === "terraform_gpg_signature" && att.status === "verified") {
    return <Chip>{t.verified}</Chip>;
  }
  return <span className="text-fg-muted">{t.notVerified}</span>;
}

const size = (r: FileRow) => formatBytes(r.row.size_bytes);

const BASE_COLUMNS: Record<Kind, readonly TableColumn<FileRow>[]> = {
  terraform: [
    {
      id: "platform",
      header: t.colOsArch,
      identity: true,
      priority: 1,
      mono: true,
      cell: (r) => platformLabel(r.row),
    },
    {
      id: "filename",
      header: t.colFilename,
      priority: 3,
      mono: true,
      truncate: "middle",
      cell: (r) => lastPathSegment(r.row.path),
    },
    { id: "size", header: t.colSize, priority: 1, kind: "numeric", cell: size },
    { id: "sha", header: t.colSha256, priority: 2, cell: sha256Cell },
    {
      id: "downloads",
      header: t.colDownloads,
      priority: 3,
      kind: "numeric",
      cell: (r) => formatNumber(r.row.download_count),
    },
    { id: "verified", header: t.colVerified, priority: 2, cell: verifiedCell },
  ],
  maven: [
    {
      id: "file",
      header: t.colFile,
      identity: true,
      priority: 1,
      mono: true,
      truncate: "middle",
      cell: (r) => lastPathSegment(r.row.path),
    },
    {
      id: "classifier",
      header: t.colClassifier,
      priority: 2,
      cell: (r) => <Chip>{mavenClassifier(r.row.path)}</Chip>,
    },
    { id: "size", header: t.colSize, priority: 1, kind: "numeric", cell: size },
    { id: "sha", header: t.colSha256, priority: 2, cell: sha256Cell },
  ],
  go: [
    {
      id: "file",
      header: t.colFile,
      identity: true,
      priority: 1,
      mono: true,
      truncate: "middle",
      cell: (r) => `${r.row.version}.${r.row.path}`,
    },
    {
      id: "role",
      header: t.colRole,
      priority: 2,
      cell: (r) => goFileRole(r.row.path),
    },
    { id: "size", header: t.colSize, priority: 1, kind: "numeric", cell: size },
    { id: "sha", header: t.colSha256, priority: 2, cell: sha256Cell },
  ],
  pypi: [
    {
      id: "file",
      header: t.colFile,
      identity: true,
      priority: 1,
      mono: true,
      truncate: "middle",
      cell: (r) => lastPathSegment(r.row.path),
    },
    {
      id: "type",
      header: t.colType,
      priority: 2,
      cell: (r) => <Chip>{r.pypi?.type ?? "other"}</Chip>,
    },
    {
      id: "tag",
      header: t.colTag,
      priority: 3,
      mono: true,
      cell: (r) => r.pypi?.tag || EMPTY_VALUE,
    },
    { id: "size", header: t.colSize, priority: 1, kind: "numeric", cell: size },
    { id: "sha", header: t.colSha256, priority: 2, cell: sha256Cell },
  ],
};

// Every row downloads exactly its own file, whatever the row selection is.
function downloadColumn(dl: RowDownload): TableColumn<FileRow> {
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
          loading={dl.pendingId === r.id}
          onClick={() => dl.onDownload(r.row.version, r.row.path)}
        />
      );
    },
  };
}

/**
 * The cached files of the selected version, all at once. Selecting a row (checkbox, Space or Enter) targets it for
 * Download and Governance, as the Version and Platform pickers do.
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
  onSelect: (version: string, path: string) => void;
  caption: string;
  download: RowDownload;
}) {
  const columns = [...BASE_COLUMNS[kind], downloadColumn(download)];
  const data: FileRow[] = rows.map((row, i) => ({
    id: selectionKey(row.version, row.path),
    row,
    detail: details[i] ?? { isLoading: true },
    pypi: pypiRows?.find((p) => p.path === row.path)?.parsed,
  }));
  const pick = (id: string) => {
    const next = parseSelectionKey(id);
    onSelect(next.version, next.path);
  };
  return (
    <Table<FileRow>
      caption={caption}
      columns={columns}
      rows={data}
      getRowLabel={(r) => lastPathSegment(r.row.path)}
      selectionMode="single"
      selected={selected ? [selectionKey(selected.version, selected.path)] : []}
      onSelectedChange={(ids) => {
        const id = ids[0];
        if (id !== undefined) pick(id);
      }}
      onRowActivate={(r) => pick(r.id)}
    />
  );
}
