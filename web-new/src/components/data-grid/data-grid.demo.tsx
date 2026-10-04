import { useState } from "react";

import { VerdictPill } from "@/components/verdict-pill";

import type { GridColumn } from "./data-grid.types";

export type PermissionRow = { id: string; name: string; grants: string[] };
export type ActivityRow = {
  id: string;
  time: string;
  action: string;
  result: "allowed" | "blocked";
  ip: string;
};
export type FieldRow = { id: string; field: string; value: string };

export const PERMISSIONS: PermissionRow[] = [
  { id: "p1", name: "upstreams:read", grants: ["owner", "auditor", "viewer"] },
  { id: "p2", name: "upstreams:write", grants: ["owner"] },
  { id: "p3", name: "governance:read", grants: ["owner", "auditor"] },
  { id: "p4", name: "governance:write", grants: ["owner"] },
  { id: "p5", name: "tokens:write", grants: ["owner"] },
];

export const permissionColumns: GridColumn<PermissionRow>[] = [
  {
    id: "permission",
    header: "Permission",
    priority: 1,
    mono: true,
    width: 160,
    maxWidth: 200,
    resizable: false,
    getValue: (r) => r.name,
  },
  { id: "owner", header: "Owner", priority: 1, minWidth: 64, resizable: false },
  {
    id: "auditor",
    header: "Auditor",
    priority: 1,
    minWidth: 64,
    resizable: false,
  },
  {
    id: "viewer",
    header: "Viewer",
    priority: 1,
    minWidth: 64,
    resizable: false,
  },
];

/** A stateful matrix: the controls really toggle. */
export function useMatrix(initial: PermissionRow[] = PERMISSIONS) {
  const [rows, setRows] = useState(initial);
  return {
    rows,
    isChecked: (row: PermissionRow, col: { id: string }) =>
      row.grants.includes(col.id),
    onCheckedChange: (
      cell: { rowId: string; columnId: string },
      checked: boolean,
    ) =>
      setRows((prev) =>
        prev.map((r) =>
          r.id === cell.rowId
            ? {
                ...r,
                grants: checked
                  ? [...r.grants, cell.columnId]
                  : r.grants.filter((g) => g !== cell.columnId),
              }
            : r,
        ),
      ),
  };
}

export const ACTIVITY: ActivityRow[] = [
  {
    id: "a1",
    time: "2026-09-29 14:02",
    action: "artifact.governance_clear lodash-es 4.17.22",
    result: "allowed",
    ip: "10.4.2.17",
  },
  {
    id: "a2",
    time: "2026-09-29 13:48",
    action: "token.create ci-deploy",
    result: "allowed",
    ip: "10.4.2.18",
  },
  {
    id: "a3",
    time: "2026-09-29 13:31",
    action: "version.block log4j-core 2.14.1",
    result: "blocked",
    ip: "10.4.3.2",
  },
];

export const activityColumns: GridColumn<ActivityRow>[] = [
  {
    id: "time",
    header: "Timestamp (UTC)",
    priority: 2,
    mono: true,
    width: 176,
    getValue: (r) => r.time,
  },
  {
    id: "action",
    header: "Action",
    priority: 1,
    getValue: (r) => r.action,
  },
  {
    id: "result",
    header: "Result",
    priority: 2,
    kind: "status",
    width: 80,
    getValue: (r) => (r.result === "allowed" ? "Allowed" : "Blocked"),
    renderCell: (r) => <VerdictPill variant="glyph" verdict={r.result} />,
  },
  {
    id: "ip",
    header: "IP address",
    priority: 3,
    mono: true,
    getValue: (r) => r.ip,
  },
];

export const FIELDS: FieldRow[] = [
  { id: "display", field: "Display name", value: "platform-team" },
];

export const fieldColumns: GridColumn<FieldRow>[] = [
  {
    id: "field",
    header: "Field",
    priority: 1,
    mono: true,
    width: 140,
    getValue: (r) => r.field,
  },
  { id: "value", header: "Value", priority: 1, getValue: (r) => r.value },
];

/** A large activity export for windowing and navigation tests. */
export function manyActivity(count: number): ActivityRow[] {
  return Array.from({ length: count }, (_, i) => ({
    id: `row-${i}`,
    time: `2026-09-29 ${String(Math.floor(i / 60) % 24).padStart(2, "0")}:${String(i % 60).padStart(2, "0")}`,
    action: `artifact.governance_clear package-${i} 1.0.${i}`,
    result: i % 5 === 0 ? ("blocked" as const) : ("allowed" as const),
    ip: `10.0.${Math.floor(i / 250)}.${i % 250}`,
  }));
}
