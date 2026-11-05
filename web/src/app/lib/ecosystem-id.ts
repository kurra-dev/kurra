const HOSTED_SUFFIX = "-published";

/**
 * What the package detail pane calls a hosted package's ecosystem internally: its ecosystem's id with "-published"
 * added, so one string tells it from the mirrors' package of that name. The API and the URL never carry it: requests
 * send the ecosystem and `hosted`, and the API refuses an ecosystem that ends in "-published". Links made before the
 * URL had `hosted` may still name it.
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
