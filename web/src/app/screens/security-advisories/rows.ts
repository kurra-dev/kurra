import { APP_BASE } from "../../lib/paths";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import type { AdvisoriesMessages } from "./advisories.messages";

/** A row of the table; the id is the coordinate (the API lists each cached version, and each image digest, once). */
export interface AdvisoryRow {
  id: string;
  row: SecurityAdvisoryRow;
}

export const rowId = (r: {
  ecosystem: string;
  name: string;
  version: string;
}) => `${r.ecosystem}|${r.name}|${r.version}`;

/** A `rowId` read back: the ecosystem and version never hold a `|`, the name may. */
export function parseRowId(
  id: string | undefined,
): { ecosystem: string; name: string; version: string } | undefined {
  if (!id) return undefined;
  const first = id.indexOf("|");
  const last = id.lastIndexOf("|");
  if (first <= 0 || last <= first || last === id.length - 1) return undefined;
  return {
    ecosystem: id.slice(0, first),
    name: id.slice(first + 1, last),
    version: id.slice(last + 1),
  };
}

export const toRows = (data: readonly SecurityAdvisoryRow[]): AdvisoryRow[] =>
  data.map((row) => ({ id: rowId(row), row }));

/** A container image digest, whose packages' advisories the row counts, rather than a package version. */
export const isImage = (r: SecurityAdvisoryRow) => r.kind === "image";

/** A digest as it is shown: its algorithm and first 12 hex characters. */
export function shortDigest(digest: string): string {
  const [algorithm, hex] = digest.split(":", 2);
  return hex ? `${algorithm}:${hex.slice(0, 12)}` : digest;
}

/** How a row is named: name@version, or name@digest shortened for an image. */
export const coordinate = (r: SecurityAdvisoryRow) =>
  `${r.name}@${isImage(r) ? shortDigest(r.version) : r.version}`;

/** The full coordinate, for copying. */
export const fullCoordinate = (r: SecurityAdvisoryRow) =>
  `${r.name}@${r.version}`;

export const rowLabel = (t: AdvisoriesMessages) => (r: AdvisoryRow) =>
  t.rowLabel(
    coordinate(r.row),
    t.severityLabel(r.row.worst_severity),
    r.row.advisory_count,
  );

/**
 * The package's page in this app: a package-detail pane selected by ecosystem, name and version, or for an image by
 * its manifest's path, as an image is looked up.
 */
export function packageHref(r: SecurityAdvisoryRow): string {
  const q = new URLSearchParams(
    isImage(r)
      ? { ecosystem: r.ecosystem, name: r.name, path: `manifests/${r.version}` }
      : { ecosystem: r.ecosystem, name: r.name, version: r.version },
  );
  return `${APP_BASE}/packages?${q.toString()}`;
}
