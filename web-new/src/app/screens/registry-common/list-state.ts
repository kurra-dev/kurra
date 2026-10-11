import {
  REGISTRY_STATES,
  type RegistryState,
} from "../../lib/types-registries";

/** The columns the registry lists sort by; each list offers the ones it has. */
export type SortKey =
  | "status"
  | "name"
  | "ecosystem"
  | "address"
  | "upstream"
  | "credential"
  | "strict"
  | "retention"
  | "created";
export type SortDir = "asc" | "desc";
const SORT_KEYS: readonly SortKey[] = [
  "status",
  "name",
  "ecosystem",
  "address",
  "upstream",
  "credential",
  "strict",
  "retention",
  "created",
];

export const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

export const parseSort = (search: Record<string, unknown>) => {
  const sort = SORT_KEYS.find((k) => k === search.sort);
  return {
    sort,
    dir:
      sort && (search.dir === "asc" || search.dir === "desc")
        ? (search.dir as SortDir)
        : undefined,
  };
};

export const splitList = (v: string | undefined): string[] =>
  v ? [...new Set(v.split(",").filter(Boolean))] : [];
export const joinList = (v: readonly string[]): string | undefined =>
  v.length > 0 ? v.join(",") : undefined;

/** The lifecycle states the URL asks for, in the order the server knows them; unknown values are dropped. */
export function statesOf(v: string | undefined): RegistryState[] {
  const asked = splitList(v);
  const known = REGISTRY_STATES.filter((s) => asked.includes(s));
  return known.length > 0 ? known : ["active"];
}
