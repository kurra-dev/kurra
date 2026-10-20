// The rules of the private-network allowlist, mirrored from the server (enterprise/netallowlist ParsePrefix) so the add
// dialog can say what is wrong before asking. The server stays the authority and answers 422 on `prefix` for anything
// this lets through.
import type { AllowlistEntry } from "../../../lib/types-network-allowlist";

/** The longest description, in characters. */
export const DESCRIPTION_MAX = 200;
/** The most entries an organization may hold, until the server's own `meta.limit` says otherwise. */
export const DEFAULT_LIMIT = 100;

export type PrefixProblem =
  "required" | "invalid" | "too-broad" | "metadata" | "reserved";

export type PrefixCheck =
  | {
      ok: true;
      /**
       * What the server stores: a CIDR with its network address (`10.20.5.1` becomes `10.20.5.1/32`), or a lowercase
       * hostname pattern. For IPv6 written with an embedded IPv4 address the form is left to the server.
       */
      prefix: string;
      kind: "cidr" | "host";
    }
  | { ok: false; problem: PrefixProblem };

interface Range {
  base: bigint;
  ones: number;
  bits: 32 | 128;
}

const V4 = 32 as const;
const V6 = 128 as const;

function v4(text: string): bigint | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(text);
  if (!m) return null;
  let value = 0n;
  for (const part of m.slice(1)) {
    // A leading zero is not an address (the server reads it as a hostname label).
    if (part.length > 1 && part.startsWith("0")) return null;
    const octet = Number(part);
    if (octet > 255) return null;
    value = (value << 8n) | BigInt(octet);
  }
  return value;
}

/** An IPv6 address as a number; `"embedded"` for the forms with a dotted IPv4 tail, which the server reads. */
function v6(text: string): bigint | null | "embedded" {
  if (!text.includes(":") || !/^[0-9a-fA-F:.]+$/.test(text)) return null;
  if (text.includes(".")) return "embedded";
  const halves = text.split("::");
  if (halves.length > 2) return null;
  const groups = (part: string) => (part === "" ? [] : part.split(":"));
  const head = groups(halves[0] ?? "");
  const tail = groups(halves[1] ?? "");
  const compressed = halves.length === 2;
  if (compressed ? head.length + tail.length > 7 : head.length !== 8)
    return null;
  const all = [...head, ...tail];
  if (!all.every((g) => /^[0-9a-fA-F]{1,4}$/.test(g))) return null;
  const fill = compressed ? 8 - head.length - tail.length : 0;
  const words = [...head, ...Array<string>(fill).fill("0"), ...tail];
  return words.reduce((acc, g) => (acc << 16n) | BigInt(parseInt(g, 16)), 0n);
}

function network(address: bigint, ones: number, bits: 32 | 128): bigint {
  const host = BigInt(bits - ones);
  return (address >> host) << host;
}

function formatV4(value: bigint): string {
  return [24n, 16n, 8n, 0n].map((s) => String((value >> s) & 0xffn)).join(".");
}

/** The same text Go's net.IP.String writes: lowercase, no leading zeros, the first longest run of two or more zeros as `::`. */
function formatV6(value: bigint): string {
  const words = Array.from({ length: 8 }, (_, i) =>
    Number((value >> BigInt((7 - i) * 16)) & 0xffffn),
  );
  let best = { start: -1, length: 0 };
  for (let i = 0; i < 8;) {
    if (words[i] !== 0) {
      i++;
      continue;
    }
    let j = i;
    while (j < 8 && words[j] === 0) j++;
    if (j - i > best.length) best = { start: i, length: j - i };
    i = j;
  }
  const hex = (w: number) => w.toString(16);
  if (best.length < 2) return words.map(hex).join(":");
  const left = words.slice(0, best.start).map(hex).join(":");
  const right = words
    .slice(best.start + best.length)
    .map(hex)
    .join(":");
  return `${left}::${right}`;
}

function range(base: bigint, ones: number, bits: 32 | 128): Range {
  return { base: network(base, ones, bits), ones, bits };
}

const addr4 = (text: string) => v4(text) ?? 0n;
const addr6 = (text: string) => {
  const value = v6(text);
  return typeof value === "bigint" ? value : 0n;
};

/** What the server's guard blocks by default, the only space an entry may sit inside. */
const BLOCKED: readonly Range[] = [
  range(addr4("127.0.0.0"), 8, V4),
  range(addr6("::1"), 128, V6),
  range(addr4("10.0.0.0"), 8, V4),
  range(addr4("172.16.0.0"), 12, V4),
  range(addr4("192.168.0.0"), 16, V4),
  range(addr6("fc00::"), 7, V6),
  range(addr4("100.64.0.0"), 10, V4),
  range(addr6("64:ff9b:1::"), 48, V6),
  range(addr6("fe80::"), 10, V6),
  range(addr4("224.0.0.0"), 4, V4),
  range(addr6("ff00::"), 8, V6),
  range(addr4("0.0.0.0"), 32, V4),
  range(addr6("::"), 128, V6),
];

/** Cloud control-plane ranges (the server's netguard set): never allowlistable, not even inside a larger range. */
const METADATA: readonly Range[] = [
  range(addr4("169.254.0.0"), 16, V4),
  range(addr4("100.100.100.200"), 32, V4),
  range(addr4("168.63.129.16"), 32, V4),
  range(addr4("192.0.0.192"), 32, V4),
  range(addr6("fd00:ec2::"), 32, V6),
  range(addr6("fd20:ce::254"), 128, V6),
];

/** Names no setting may approve: cloud metadata services and the local aliases. */
function neverAllowlistableName(host: string): boolean {
  if (host === "localhost" || host.endsWith(".localhost")) return true;
  if (
    host === "host.docker.internal" ||
    host === "gateway.docker.internal" ||
    host === "kubernetes.docker.internal"
  )
    return true;
  if (host === "metadata.goog" || host === "metadata.tencentyun.com")
    return true;
  for (const name of ["metadata.google.internal", "instance-data.ec2.internal"])
    if (host === name || host.endsWith(`.${name}`)) return true;
  return (
    host.startsWith("instance-data.") && host.endsWith(".compute.internal")
  );
}

/** The local host: loopback and the unspecified address, which connects to it. Never allowlistable. */
const LOCALHOST: readonly Range[] = [
  range(addr4("127.0.0.0"), 8, V4),
  range(addr6("::1"), 128, V6),
  range(addr4("0.0.0.0"), 32, V4),
  range(addr6("::"), 128, V6),
];

function contains(outer: Range, inner: Range): boolean {
  if (outer.bits !== inner.bits || inner.ones < outer.ones) return false;
  const shift = BigInt(outer.bits - outer.ones);
  return inner.base >> shift === outer.base >> shift;
}

function hostLabel(label: string): boolean {
  return /^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$/.test(label);
}

function checkHost(raw: string): PrefixCheck {
  const pattern = raw.startsWith("*.") ? raw.slice(2) : raw;
  const host = (
    pattern.endsWith(".") ? pattern.slice(0, -1) : pattern
  ).toLowerCase();
  if (host === "" || host.length > 253)
    return { ok: false, problem: "invalid" };
  if (!host.split(".").every(hostLabel))
    return { ok: false, problem: "invalid" };
  if (neverAllowlistableName(host)) return { ok: false, problem: "reserved" };
  const stored = raw.endsWith(".") ? raw.slice(0, -1) : raw;
  return { ok: true, prefix: stored.toLowerCase(), kind: "host" };
}

/**
 * Checks what the person typed the way the server does: a CIDR (a bare address becomes /32 or /128) that lies entirely
 * inside the private, link-local and similar ranges and never covers a cloud metadata address or the local host, or
 * else a hostname pattern (an exact name, or `*.domain` for the domain and everything under it).
 */
export function checkPrefix(input: string): PrefixCheck {
  const raw = input.trim();
  if (raw === "") return { ok: false, problem: "required" };

  const slash = raw.indexOf("/");
  const addressText = slash === -1 ? raw : raw.slice(0, slash);
  const maskText = slash === -1 ? null : raw.slice(slash + 1);

  const four = v4(addressText);
  const six = four === null ? v6(addressText) : null;
  if (six === "embedded") return { ok: true, prefix: raw, kind: "cidr" };
  const address = four ?? six;
  const bits = four !== null ? V4 : V6;
  const maskOk = maskText === null || /^\d{1,3}$/.test(maskText);
  const ones = maskText === null ? bits : Number(maskText);
  if (address === null || !maskOk || ones > bits) return checkHost(raw);

  const candidate = range(address, ones, bits);
  // Inside a control-plane range it is never too broad, only refused as metadata.
  if (METADATA.some((m) => contains(m, candidate)))
    return { ok: false, problem: "metadata" };
  // Too broad next: a range that includes public addresses is the more useful thing to say than that it also happens to
  // include a metadata address (the server refuses both).
  if (!BLOCKED.some((r) => contains(r, candidate)))
    return { ok: false, problem: "too-broad" };
  if (METADATA.some((m) => contains(candidate, m)))
    return { ok: false, problem: "metadata" };
  if (LOCALHOST.some((l) => contains(candidate, l) || contains(l, candidate)))
    return { ok: false, problem: "reserved" };
  const text =
    bits === V4 ? formatV4(candidate.base) : formatV6(candidate.base);
  return { ok: true, prefix: `${text}/${ones}`, kind: "cidr" };
}

/** Description length in characters, as the server counts it, after trimming. */
export function descriptionLength(text: string): number {
  return [...text.trim()].length;
}

/** Whether `prefix` (canonical) is already an entry. */
export function isDuplicate(
  prefix: string,
  entries: readonly AllowlistEntry[],
): boolean {
  return entries.some((e) => e.prefix === prefix);
}

/** Why adding is not possible right now, or nothing: the list is at the organization's limit. */
export function atLimit(count: number, limit: number | undefined): boolean {
  return count >= (limit ?? DEFAULT_LIMIT);
}
