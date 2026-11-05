import type { GovernanceOverride } from "../../lib/types-shell";
import { splitList } from "./blocked-state";

/** The `by` value of an override nobody set. */
export const AUTOMATED = "-";

/** One row of an overrides list. `id` is the identity the table and the selection use: an override has no id of its own. */
export interface OverrideRow extends GovernanceOverride {
  id: string;
}

// A hosted package and the mirrors' package of the same name are different rows.
export const rowId = (o: GovernanceOverride): string =>
  `${o.ecosystem}${o.hosted ? ":hosted" : ""}/${o.name}@${o.version ?? ""}`;
export const toRow = (o: GovernanceOverride): OverrideRow => ({
  ...o,
  id: rowId(o),
});

/** Who set it, as the filter knows them: the user id. */
export const setByKey = (o: GovernanceOverride): string | undefined =>
  o.set_by_id || undefined;
/** Who set it, as a person reads it: the display name where the server sends one, else the id. */
export const setByLabel = (o: GovernanceOverride): string | undefined =>
  o.set_by_name || setByKey(o);

/** A block with no person recorded as setting it (for example, the account was deleted): the page offers no Clear for it. */
export const isAutomated = (o: GovernanceOverride): boolean =>
  o.decision === "block" && !setByKey(o);

export interface OverrideFilters {
  q?: string;
  /** Comma list of server ecosystem ids; each covers the mirrors' and the hosted packages of it. */
  ecosystem?: string;
  /** Comma list of who set the override; `-` stands for no one recorded. */
  by?: string;
}

/** The overrides that match the filters, newest first. */
export function applyOverrideFilters(
  all: readonly GovernanceOverride[],
  f: OverrideFilters,
): OverrideRow[] {
  const eco = splitList(f.ecosystem);
  const by = splitList(f.by);
  const q = (f.q ?? "").trim().toLowerCase();
  return all
    .filter(
      (o) =>
        (eco.length === 0 || eco.includes(o.ecosystem)) &&
        (by.length === 0 || by.includes(setByKey(o) || AUTOMATED)) &&
        (q === "" ||
          [
            o.name,
            o.version,
            o.reason,
            o.set_by_name,
            o.set_by_id,
            o.ecosystem,
          ].some((field) => field?.toLowerCase().includes(q))),
    )
    .map(toRow)
    .sort(
      (a, b) =>
        Date.parse(b.set_at) - Date.parse(a.set_at) || a.id.localeCompare(b.id),
    );
}

export const appliedOverrideFilterCount = (f: OverrideFilters): number =>
  splitList(f.ecosystem).length +
  splitList(f.by).length +
  (f.q?.trim() ? 1 : 0);
