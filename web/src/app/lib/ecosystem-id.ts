const HOSTED_SUFFIX = "-published";

/**
 * What the pane and the endpoints that predate the API's `hosted` flag (governance, SBOM, advisory verdicts) call a
 * hosted package's ecosystem: its ecosystem's id with "-published" added. The API and the URL never carry it; they
 * say `hosted`.
 */
export function catalogEcosystem(ecosystem: string, hosted?: boolean): string {
  return hosted && !ecosystem.endsWith(HOSTED_SUFFIX)
    ? ecosystem + HOSTED_SUFFIX
    : ecosystem;
}

/** Splits an id as catalogEcosystem makes it back into the ecosystem and whether it is hosted. */
export function splitCatalogEcosystem(id: string): {
  ecosystem: string;
  hosted: boolean;
} {
  const base = id.endsWith(HOSTED_SUFFIX)
    ? id.slice(0, -HOSTED_SUFFIX.length)
    : "";
  return base
    ? { ecosystem: base, hosted: true }
    : { ecosystem: id, hosted: false };
}
