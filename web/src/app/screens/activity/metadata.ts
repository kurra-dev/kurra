/** The words the known metadata keys and values are shown with. */
export interface MetadataLabels {
  decision: string;
  ecosystem: string;
  package: string;
  appliesTo: string;
  version: string;
  reason: string;
  scope: string;
  acceptedAdvisories: string;
  expires: string;
  thisVersion: string;
  everyVersion: string;
  anyAdvisory: string;
  never: string;
  scopes: Record<string, string>;
}

/** One labelled row of an event's metadata. A time is rendered by the caller from `iso`; a list from `items`. */
export type MetadataRow =
  | { key: string; label: string; kind: "text"; text: string }
  | { key: string; label: string; kind: "list"; items: string[] }
  | { key: string; label: string; kind: "time"; iso: string };

/** Shown elsewhere in the detail, so not repeated here. */
const HIDDEN_KEYS = new Set(["ci_actor"]);

const KNOWN_ORDER = [
  "decision",
  "ecosystem",
  "package",
  "applies_to",
  "version",
  "reason",
  "scope",
  "accepted_advisory_ids",
  "expires_at",
] as const;

/** A value of an unknown key as text: strings and numbers as they are, arrays joined, anything else as compact JSON. */
export function genericText(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean")
    return String(value);
  if (value === null || value === undefined) return "";
  if (Array.isArray(value)) return value.map((v) => genericText(v)).join(", ");
  return JSON.stringify(value);
}

function known(
  key: (typeof KNOWN_ORDER)[number],
  value: unknown,
  l: MetadataLabels,
): MetadataRow {
  const text = (label: string, shown = genericText(value)): MetadataRow => ({
    key,
    label,
    kind: "text",
    text: shown,
  });
  switch (key) {
    case "decision":
      return text(l.decision);
    case "ecosystem":
      return text(l.ecosystem);
    case "package":
      return text(l.package);
    case "version":
      return text(l.version);
    case "reason":
      return text(l.reason);
    case "applies_to":
      return text(
        l.appliesTo,
        value === "version"
          ? l.thisVersion
          : value === "every_version"
            ? l.everyVersion
            : genericText(value),
      );
    case "scope":
      return text(
        l.scope,
        typeof value === "string"
          ? (l.scopes[value] ?? value)
          : genericText(value),
      );
    case "accepted_advisory_ids":
      if (value === "any") return text(l.acceptedAdvisories, l.anyAdvisory);
      if (Array.isArray(value))
        return value.length === 0
          ? text(l.acceptedAdvisories, l.anyAdvisory)
          : {
              key,
              label: l.acceptedAdvisories,
              kind: "list",
              items: value.map((v) => genericText(v)),
            };
      return text(l.acceptedAdvisories);
    case "expires_at":
      if (value === "never") return text(l.expires, l.never);
      if (typeof value === "string" && !Number.isNaN(Date.parse(value)))
        return { key, label: l.expires, kind: "time", iso: value };
      return text(l.expires);
  }
}

/** An event's metadata as labelled rows: the known keys first, in a fixed order and in words, then the rest as they are. */
export function metadataRows(
  metadata: Record<string, unknown> | undefined,
  labels: MetadataLabels,
): MetadataRow[] {
  if (!metadata) return [];
  const rows: MetadataRow[] = [];
  for (const key of KNOWN_ORDER)
    if (key in metadata) rows.push(known(key, metadata[key], labels));
  for (const [key, value] of Object.entries(metadata)) {
    if ((KNOWN_ORDER as readonly string[]).includes(key)) continue;
    if (HIDDEN_KEYS.has(key)) continue;
    rows.push({ key, label: key, kind: "text", text: genericText(value) });
  }
  return rows;
}
