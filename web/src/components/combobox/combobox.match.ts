/** The design system's own matcher: case-insensitive substring (CMB-11: highlight and filter agree). */
export function matchRange(
  label: string,
  query: string,
): readonly [number, number] | null {
  const q = query.trim().toLowerCase();
  if (q === "") return null;
  const at = label.toLowerCase().indexOf(q);
  return at < 0 ? null : [at, at + q.length];
}

export function matchesQuery(
  item: { label: string; keywords?: readonly string[] },
  query: string,
): boolean {
  const q = query.trim().toLowerCase();
  if (q === "") return true;
  return (
    item.label.toLowerCase().includes(q) ||
    (item.keywords ?? []).some((k) => k.toLowerCase().includes(q))
  );
}
