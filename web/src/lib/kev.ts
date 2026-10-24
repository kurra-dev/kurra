// Pure logic for known-exploited (CISA KEV) entries. The server sends the catalogue's facts; everything here derives
// what to show from them. Copy lives in kev.messages.ts. A KEV entry is a statement by CISA, not a grade, so it is
// never converted into an exploit-likelihood tier or the reverse.
import type { EpssReading } from "./epss";

/** The shape the API sends for one catalogue entry; dates are YYYY-MM-DD. */
export interface KevEntry {
  cve: string;
  vulnerability_name: string;
  vendor_project: string;
  product: string;
  /** When CISA listed the CVE. */
  date_added: string;
  /** CISA's remediation due date for US federal civilian agencies; not anyone else's deadline. */
  due_date?: string;
  required_action: string;
  known_ransomware_use: boolean;
  /** Links from the catalogue's notes: some are CISA's own, the rest belong to other sites. */
  reference_urls: readonly string[];
}

/** True when any entry is linked to ransomware campaigns. */
export const hasRansomware = (
  entries: readonly Pick<KevEntry, "known_ransomware_use">[] | undefined,
): boolean => !!entries?.some((e) => e.known_ransomware_use);

/**
 * One number to sort exploit signals by. A plain KEV row scores 2 to 3 and a ransomware-linked one 4 to 5 (the
 * probability, 0 to 1, breaks ties inside each), so a plain row with probability 0.9 never outranks a
 * ransomware-linked row with 0.1, and every KEV row outranks every EPSS-only row. A KEV row with no EPSS reading
 * scores exactly 2 or 4 rather than NaN: new CVEs often have no score yet. A row with neither signal is null, which
 * callers keep last in both directions.
 */
export function kevScore(
  kev: { ransomware: boolean } | undefined,
  epss: Pick<EpssReading, "probability"> | undefined,
): number | null {
  const p = epss?.probability ?? 0;
  if (kev) return 2 + (kev.ransomware ? 2 : 0) + p;
  return epss ? p : null;
}

/** A catalogue link that is safe to render as an anchor, with the host to show beside it. */
export interface KevLink {
  href: string;
  host: string;
}

/**
 * Only https links without credentials become anchors: the host (punycode, from the parsed URL, never a substring of
 * the text) is shown so a look-alike is visible. Anything else is dropped.
 */
export function safeKevLinks(urls: readonly string[]): KevLink[] {
  const out: KevLink[] = [];
  for (const raw of urls) {
    let u: URL;
    try {
      u = new URL(raw);
    } catch {
      continue;
    }
    if (u.protocol !== "https:" || u.username || u.password || !u.hostname)
      continue;
    out.push({ href: u.href, host: u.hostname });
  }
  return out;
}
