// Hostnames of a hostname-addressed registry (Docker, Terraform, OCI Helm): the checks the console repeats before it asks the
// server, and the DNS records a customer-owned name needs. The server stays the authority (internal/registries: hostname.go,
// hostname_verify.go; internal/api/registry_hostnames.go); it also refuses what needs the public suffix list, such as a bare
// registrable domain, which the console does not ship.
import type { HostnameChallenge, Registry } from "../../lib/types-registries";
import { RESERVED_LABELS, SLUG_MAX } from "./registry-model";

export const HOSTNAME_MAX = 253; // a DNS name

export type HostnameProblem =
  | "required"
  | "too-long"
  | "invalid"
  | "one-label"
  | "numeric-tld"
  | "base-domain"
  | "nested"
  | "reserved"
  | null;

/** One host of a registry, as the API lists it. */
export type RegistryHostname = NonNullable<Registry["hostnames"]>[number];

/** How a custom hostname outside the registry base domain is proven (GET /api/v1/discovery). */
export type HostnameVerify = "cname" | "off";

/**
 * The server words a field's refusal to follow the field's name ("hostname is not verified: ..."), so it starts mid-sentence
 * ("is not verified: ..."). Shown on its own, it needs its leading verb dropped and a capital: "Not verified: ...".
 */
export function serverSentence(message: string): string {
  const text = message.replace(/^is /, "");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** The form the server compares and stores a hostname in: lowercase, no surrounding space, no trailing dot. */
export const normalizeHostname = (raw: string): string =>
  raw.trim().replace(/\.$/, "").toLowerCase();

/** A name below the registry base domain (not the domain itself). */
export const isUnderBaseDomain = (host: string, baseDomain: string): boolean =>
  baseDomain !== "" && host.endsWith(`.${baseDomain}`);

/** Whether one label is a lowercase DNS label that is not punycode and has no "--" at 3-4 (the server's host rules). */
function labelProblem(label: string): boolean {
  if (label === "" || label.length > SLUG_MAX) return true;
  if (!/^[a-z0-9-]+$/.test(label)) return true;
  if (label.startsWith("-") || label.endsWith("-")) return true;
  if (label.startsWith("xn--")) return true;
  return label.length >= 4 && label.slice(2, 4) === "--";
}

/**
 * Whether `raw` can be a registry hostname. A name under the base domain is exactly one more label, and not a platform label;
 * any other name is a full name of two or more labels. Empty is "required" here; the form decides whether it may be empty.
 */
export function validateHostname(
  raw: string,
  baseDomain: string,
): HostnameProblem {
  const host = normalizeHostname(raw);
  if (!host) return "required";
  if (host.length > HOSTNAME_MAX) return "too-long";
  const labels = host.split(".");
  if (labels.some(labelProblem)) return "invalid";
  if (labels.length < 2) return "one-label";
  if (/^\d+$/.test(labels[labels.length - 1]!)) return "numeric-tld";
  if (host === baseDomain) return "base-domain";
  if (isUnderBaseDomain(host, baseDomain)) {
    const label = host.slice(0, -(baseDomain.length + 1));
    if (label.includes(".")) return "nested";
    if (RESERVED_LABELS.has(label)) return "reserved";
  }
  return null;
}

/**
 * The slug the server derives when a registry is created with a hostname and no slug (registries.SlugFromHostname): the name
 * with its dots turned to hyphens, cut to a slug's length.
 */
export function slugFromHostname(hostname: string): string {
  const slug = normalizeHostname(hostname).replaceAll(".", "-");
  return slug.slice(0, SLUG_MAX).replace(/^-+|-+$/g, "");
}

/** `<slug>.<base domain>`: the host every hostname-addressed registry keeps for life. */
export const platformHostname = (slug: string, baseDomain: string): string =>
  slug && baseDomain ? `${slug}.${baseDomain}` : "";

export interface DnsRecord {
  name: string;
  type: "CNAME" | "TXT";
  value: string;
}

/** The record that proves a customer-owned name belongs to a registry: the name points at the registry's platform host. */
export const cnameRecord = (hostname: string, platform: string): DnsRecord => ({
  name: normalizeHostname(hostname),
  type: "CNAME",
  value: platform,
});

/** The record that shows which tenant is claiming the name: a CNAME alone does not say who asked. */
export const challengeRecord = (
  hostname: string,
  challenge: HostnameChallenge,
): DnsRecord => ({
  name: `${challenge.record_label}.${normalizeHostname(hostname)}`,
  type: "TXT",
  value: challenge.record_value,
});

/** The records to add for `hostname`, one to a line. The second is left out while the challenge is not known. */
export const dnsLines = (
  hostname: string,
  platform: string,
  challenge: HostnameChallenge | undefined,
): string =>
  [
    cnameRecord(hostname, platform),
    ...(challenge ? [challengeRecord(hostname, challenge)] : []),
  ]
    .map(dnsLine)
    .join("\n");

/** A record as one line to copy: name, type, value. */
export const dnsLine = (r: DnsRecord): string =>
  `${r.name}  ${r.type}  ${r.value}`;

/**
 * Whether the person has to set up DNS before the server will accept `hostname`: it is outside the base domain and the
 * deployment verifies such names.
 */
export const needsDnsRecord = (
  hostname: string,
  baseDomain: string,
  verify: HostnameVerify,
): boolean =>
  verify === "cname" &&
  hostname !== "" &&
  !isUnderBaseDomain(normalizeHostname(hostname), baseDomain);

/** The hosts of a registry, the primary first; a registry the API gave no list for has just its primary. */
export function hostsOf(registry: Registry): RegistryHostname[] {
  if (registry.hostnames?.length) return [...registry.hostnames];
  if (!registry.hostname) return [];
  return [
    {
      hostname: registry.hostname,
      kind: "platform",
      primary: true,
      created_at: registry.created_at,
    },
  ];
}

/** Custom hosts count against the registry's limit: the primary, and replaced ones that still serve. */
export const customHostCount = (hosts: readonly RegistryHostname[]): number =>
  hosts.filter((h) => h.kind === "custom").length;

/** Only a custom host that is not the primary can be released; the platform host stays for life. */
export const canRelease = (h: RegistryHostname): boolean =>
  h.kind === "custom" && !h.primary;

/** `failing`: the host's DNS stopped pointing at the registry. `verified`: it was proven. `unchecked`: nothing proves it. */
export function hostStatus(
  h: RegistryHostname,
): "failing" | "verified" | "unchecked" {
  if (h.verify_failing_since) return "failing";
  return h.verified_at ? "verified" : "unchecked";
}

/** Whether `limit` (0 is unlimited) leaves room for one more custom host. */
export const hasRoomForHost = (
  used: number,
  limit: number | undefined,
): boolean => !limit || used < limit;
