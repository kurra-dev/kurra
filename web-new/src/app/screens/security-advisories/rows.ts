import { APP_BASE } from "../../lib/paths";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import { advisoriesMessages as t } from "./advisories.messages";

/** A row of the table; the id is the coordinate (the API lists each cached version once). */
export interface AdvisoryRow {
  id: string;
  row: SecurityAdvisoryRow;
}

export const rowId = (r: {
  ecosystem: string;
  name: string;
  version: string;
}) => `${r.ecosystem}|${r.name}|${r.version}`;

export const toRows = (data: readonly SecurityAdvisoryRow[]): AdvisoryRow[] =>
  data.map((row) => ({ id: rowId(row), row }));

export const coordinate = (r: SecurityAdvisoryRow) => `${r.name}@${r.version}`;

export const severityLabel = (severity: string) =>
  t.severity[severity] ?? (severity || t.noSeverity);

export const rowLabel = (r: AdvisoryRow) =>
  t.rowLabel(
    coordinate(r.row),
    severityLabel(r.row.worst_severity),
    r.row.advisory_count,
  );

/** The package's page in this app (a package-detail pane selected by ecosystem, name and version). */
export function packageHref(r: SecurityAdvisoryRow): string {
  const q = new URLSearchParams({
    ecosystem: r.ecosystem,
    name: r.name,
    version: r.version,
  });
  return `${APP_BASE}/packages?${q.toString()}`;
}
