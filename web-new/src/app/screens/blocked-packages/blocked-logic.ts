import { APP_BASE } from "../../lib/paths";
import type { BlockedEntry } from "../../lib/types-blocked";
import { exceptionSupported, recheckSupported } from "./exception-logic";

/** Where a reference id links to, or null when it has no page of its own (plain text). */
export function referenceHref(id: string): string | null {
  const trimmed = id.trim();
  return /^GHSA-[0-9a-z-]+$/i.test(trimmed)
    ? `https://github.com/advisories/${trimmed}`
    : null;
}

/** The package as one identity string: `name@version`, else the file name, else the name alone. */
export function packageIdentity(
  e: Pick<BlockedEntry, "name" | "version" | "path">,
): string {
  if (e.version) return `${e.name}@${e.version}`;
  return e.path ? `${e.name} (${e.path})` : e.name;
}

/** The package browser's address for the entry's package (and version), in the current tenant. */
export function packageHref(
  e: Pick<BlockedEntry, "ecosystem" | "name" | "version">,
): string {
  const q = new URLSearchParams({ ecosystem: e.ecosystem, name: e.name });
  if (e.version) q.set("version", e.version);
  return `${APP_BASE}/packages?${q.toString()}`;
}

export interface RowActions {
  view: boolean;
  recheck: boolean;
  addException: boolean;
  block: boolean;
  removeException: boolean;
}

/** Which row actions an entry offers: writes need governance:write, and each also depends on the entry's state. */
export function rowActions(
  e: Pick<BlockedEntry, "gate" | "status" | "decision">,
  canWrite: boolean,
): RowActions {
  const active = e.status === "active";
  return {
    view: true,
    recheck:
      canWrite &&
      recheckSupported(e.gate) &&
      (active || e.status === "excepted"),
    addException: canWrite && exceptionSupported(e.gate) && active,
    block: canWrite && e.decision === "quarantine" && active,
    removeException: canWrite && e.status === "excepted",
  };
}
