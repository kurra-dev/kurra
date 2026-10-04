import {
  REGISTRY_STATES,
  type RegistryState,
} from "../../lib/types-registries";

export type SortKey = "name" | "ecosystem" | "created";
export type SortDir = "asc" | "desc";

export const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

export const parseSort = (search: Record<string, unknown>) => {
  const sort =
    search.sort === "name" ||
    search.sort === "ecosystem" ||
    search.sort === "created"
      ? (search.sort as SortKey)
      : undefined;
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
