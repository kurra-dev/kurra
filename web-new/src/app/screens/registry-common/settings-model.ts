// The per-ecosystem settings the pages edit (internal/registries/settings.go). Other keys of a registry's settings (apt
// architectures, origin and label, apk branches, repositories and architectures, Helm chart_hosts) are carried through untouched: PATCH replaces the whole object.
import type { Registry, RegistryKind } from "../../lib/types-registries";

export interface SettingOption {
  value: string;
  label: string;
}

interface Base {
  key: string;
  label: string;
  help: string;
}
export type SettingField =
  | (Base & {
      type: "select";
      options: readonly SettingOption[];
      default: string;
    })
  | (Base & { type: "switch"; default: boolean })
  | (Base & {
      type: "int";
      min: number;
      max: number;
      /** Unset (empty) is a valid value that means "off"/"default": the key is then removed. */
      default: number | null;
    });

const opts = (...pairs: [string, string][]): SettingOption[] =>
  pairs.map(([value, label]) => ({ value, label }));

/** The settings a person can change for a registry of this ecosystem and kind. */
export function settingFields(
  ecosystem: string,
  kind: RegistryKind,
  settings: Record<string, unknown>,
): SettingField[] {
  if (kind === "mirror") {
    if (ecosystem === "docker")
      return [
        {
          key: "blob_fetch_mode",
          type: "select",
          label: "Layer fetch mode",
          help: "Cache first downloads, scans and checks a layer against policy before serving it. Direct streams the first pull of a layer while it is stored, so that pull is not scanned or held by policy. Changing it is audited.",
          options: opts(
            ["cache_first", "Cache first (default)"],
            ["direct", "Direct stream"],
          ),
          default: "cache_first",
        },
      ];
    if (ecosystem === "terraform")
      return [
        {
          key: "module_passthrough",
          type: "select",
          label: "Module sources kurra can't cache",
          help: "A module whose source is git, hg, s3, gcs or a subdirectory is fetched by Terraform from its own host. Allow hands the source to the client; Block refuses it, for teams that need every module byte through kurra.",
          options: opts(["allow", "Allow (default)"], ["block", "Block"]),
          default: "allow",
        },
      ];
    if (ecosystem === "helm" && settings.oci !== true)
      return [
        {
          key: "merge_pruned_versions",
          type: "switch",
          label: "Keep versions the upstream pruned",
          help: "Also list cached chart versions the upstream's index no longer lists. Changing it is audited.",
          default: false,
        },
      ];
    return [];
  }
  switch (ecosystem) {
    case "pypi":
      return [
        {
          key: "attestations",
          type: "select",
          label: "Attestations (PEP 740)",
          help: "What an upload's attestations do. Require valid refuses an upload whose attestation is missing or does not verify; it proves a bundle verifies, not who published it.",
          options: opts(
            ["accept", "Accept and verify (default)"],
            ["ignore", "Ignore"],
            ["require-valid", "Require valid"],
          ),
          default: "accept",
        },
      ];
    case "maven":
      return [
        {
          key: "version_policy",
          type: "select",
          label: "Version policy",
          help: "A release registry rejects -SNAPSHOT versions, a snapshot registry rejects everything else.",
          options: opts(
            ["mixed", "Releases and snapshots (default)"],
            ["release", "Releases only"],
            ["snapshot", "Snapshots only"],
          ),
          default: "mixed",
        },
        {
          key: "signature_policy",
          type: "select",
          label: "Signature policy",
          help: "Verify checks deployed .asc signatures against registered keys. Require also withholds a version until every file has a valid signature. kurra never signs.",
          options: opts(["verify", "Verify (default)"], ["require", "Require"]),
          default: "verify",
        },
      ];
    case "rpm":
      return [signing("repomd.xml")];
    case "apk":
      return [signing("APKINDEX")];
    case "apt":
      return [
        signing("Release file"),
        {
          key: "valid_until_days",
          type: "int",
          label: "Release validity",
          help: "Give every Release file a Valid-Until this many days after its date, so a repository that stops being re-signed stops being trusted. Empty means it does not expire.",
          min: 1,
          max: 365,
          default: null,
        },
      ];
    case "docker":
    case "helm":
      return [
        {
          key: "gc_grace_hours",
          type: "int",
          label: "Garbage collection grace",
          help: "Hours an unreferenced blob is kept, so a push still under way can refer to it. 1 to 720, default 24.",
          min: 1,
          max: 720,
          default: 24,
        },
        {
          key: "untagged_retention_days",
          type: "int",
          label: "Untagged manifest retention",
          help: "Remove manifests no tag, index or subject keeps once they were first pushed this many days ago. Empty keeps them for ever.",
          min: 1,
          max: 3650,
          default: null,
        },
      ];
    default:
      return [];
  }
}

const signing = (what: string): SettingField => ({
  key: "signing",
  type: "select",
  label: "Repository signing",
  help: `With tenant signing a new ${what} is held back until you upload a signature of it that verifies against a registered key. kurra never signs. None serves it unsigned at once.`,
  options: opts(["none", "None (default)"], ["tenant", "Tenant signs"]),
  default: "none",
});

/** The current value of a field as the form shows it: a string for select and int ("" for unset), a boolean for switch. */
export function fieldValue(
  settings: Record<string, unknown>,
  field: SettingField,
): string | boolean {
  const raw = settings[field.key];
  if (field.type === "switch")
    return typeof raw === "boolean" ? raw : field.default;
  if (field.type === "select")
    return typeof raw === "string" && raw ? raw : field.default;
  if (typeof raw === "number") return String(raw);
  return field.default === null ? "" : String(field.default);
}

/** What the form submitted for a field, "" for an unset int. */
export type FieldInput = string | boolean;

export type IntProblem = "invalid" | "range" | null;
export function validateInt(v: string, field: SettingField): IntProblem {
  if (field.type !== "int") return null;
  const t = v.trim();
  if (!t) return null;
  if (!/^\d+$/.test(t)) return "invalid";
  const n = Number(t);
  return n < field.min || n > field.max ? "range" : null;
}

/**
 * The settings object to send: the registry's own with every edited field applied. An int left empty removes its key (the
 * server then uses the default or "off"). Returns undefined when nothing changed, so the PATCH leaves settings alone.
 */
export function mergeSettings(
  registry: Registry,
  fields: readonly SettingField[],
  inputs: Readonly<Record<string, FieldInput>>,
): Record<string, unknown> | undefined {
  const next: Record<string, unknown> = { ...registry.settings };
  let changed = false;
  for (const f of fields) {
    const input = inputs[f.key];
    if (input === undefined) continue;
    const before = fieldValue(registry.settings, f);
    if (input === before) continue;
    changed = true;
    if (f.type === "int") {
      const t = String(input).trim();
      if (t) next[f.key] = Number(t);
      else delete next[f.key];
    } else next[f.key] = input;
  }
  return changed ? next : undefined;
}
