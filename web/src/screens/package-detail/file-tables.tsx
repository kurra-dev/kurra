import type { ReactNode } from "react";

import { formatBytes } from "@/lib/utils";
import type { ArtifactSummary } from "@/lib/types";
import { Card, CardTitle } from "@/components/ui/card";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { AttestationCell, Sha256Cell, type FileDetailsQuery } from "./cells";
import {
  goFileRole,
  isRowSelected,
  lastPathSegment,
  mavenClassifier,
  platformLabel,
  selectableRowProps,
} from "./format";

// PyPIRow is versionList's raw ArtifactSummary plus the filename this
// screen reconstructed a version/type/tag from (see parsePyPIFilename).
export type PyPIRow = ArtifactSummary & {
  parsed: { version: string; type: "sdist" | "wheel" | "other"; tag: string };
};

// TerraformPlatformsTable — one row per cached os_arch archive
// (registry.Artifact.Platform), replacing the Platform selector's
// one-at-a-time dropdown with all of a version's platforms at once. See
// PackageDetailTerraform.dc.html.
export function TerraformPlatformsTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>OS / Arch</TableHead>
          <TableHead>Filename</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
          <TableHead>Downloads</TableHead>
          <TableHead>Verified</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">{platformLabel(row)}</TableCell>
            <TableCell className="whitespace-nowrap font-mono text-xs">{lastPathSegment(row.path)}</TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
            <TableCell className="whitespace-nowrap">{row.download_count.toLocaleString()}</TableCell>
            <TableCell>
              <AttestationCell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// MavenFilesTable — a jar's sources/javadoc/pom siblings side-by-side
// instead of one at a time behind the Platform selector; every value
// already comes from the same rows/lookups the generic page already
// fetches. See PackageDetailMaven.dc.html.
export function MavenFilesTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>File</TableHead>
          <TableHead>Classifier</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">{lastPathSegment(row.path)}</TableCell>
            <TableCell>
              <span className="inline-flex rounded border border-border bg-surface-alt px-1.5 py-0.5 text-[10px] font-semibold text-text-muted">
                {mavenClassifier(row.path)}
              </span>
            </TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// GoFilesTable — the module proxy protocol's fixed info/mod/zip triple
// surfaced all at once; the .mod row's checksum in particular is what a
// supply-chain review wants without pulling the full .zip first. See
// PackageDetailGo.dc.html.
export function GoFilesTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>File</TableHead>
          <TableHead>Role</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">
              {row.version}.{row.path}
            </TableCell>
            <TableCell className="whitespace-nowrap">{goFileRole(row.path)}</TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// PyPIFilesTable — one release's sdist + wheels grouped by the
// reconstructed version, matching PackageDetailPyPI.dc.html.
export function PyPIFilesTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: PyPIRow[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>File</TableHead>
          <TableHead>Type</TableHead>
          <TableHead>Tag</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">{lastPathSegment(row.path)}</TableCell>
            <TableCell>
              <span className="inline-flex rounded border border-border bg-surface-alt px-1.5 py-0.5 text-[10px] font-semibold text-text-muted">
                {row.parsed.type}
              </span>
            </TableCell>
            <TableCell className="whitespace-nowrap font-mono text-xs">{row.parsed.tag || "–"}</TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// VersionSummaryCard is the small rollup (namespace/module/group, files
// cached, most-recently-cached, total downloads) every multi-file
// ecosystem's table sits under, replacing the generic single-row Metadata
// card for these ecosystems.
export function VersionSummaryCard({
  items,
}: {
  items: { label: string; value: ReactNode; mono?: boolean }[];
}) {
  return (
    <Card className="mb-4">
      <CardTitle className="mb-3">Version Summary</CardTitle>
      <dl className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
        {items.map((item) => (
          <div key={item.label}>
            <dt className="text-xs uppercase tracking-wide text-text-muted">{item.label}</dt>
            <dd className={item.mono ? "break-all font-mono text-xs" : undefined}>{item.value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}
