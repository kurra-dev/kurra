/** A CIDR: IPv4 a.b.c.d/0-32 or IPv6 (colons) /0-128. The server parses it for real. */
export function looksLikeCidr(v: string): boolean {
  const m = /^([0-9a-fA-F:.]+)\/(\d{1,3})$/.exec(v.trim());
  if (!m) return false;
  const bits = Number(m[2]);
  if (m[1]!.includes(":")) return bits <= 128;
  const parts = m[1]!.split(".");
  return (
    bits <= 32 &&
    parts.length === 4 &&
    parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255)
  );
}
