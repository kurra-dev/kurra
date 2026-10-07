import type { BlockedEntry } from "../../lib/types-blocked";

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
