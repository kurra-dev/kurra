// The per-ecosystem settings the pages edit (internal/registries/settings.go). Other keys of a registry's settings (apt
// architectures, origin and label, apk branches, repositories and architectures, Helm chart_hosts) are carried through untouched: PATCH replaces the whole object.
import { t } from "@lingui/core/macro";

import type {
  DeliveryCapability,
  DeliveryMode,
  Registry,
  RegistryKind,
} from "../../lib/types-registries";

export interface SettingOption {
  value: string;
  label: string;
  /** Shown but not choosable (for example redirect delivery on storage that can't presign). */
  disabled?: boolean;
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
    /** The value that means "not set": choosing it removes the key, and the server then inherits. */
    unset?: string;
    /** The whole control isn't available: it is shown with its reason in `help` and sends nothing. */
    disabled?: boolean;
    /** More sentences under `help`, such as the server's warnings. */
    notes?: readonly string[];
    /** A link the help points at, drawn by the form (which knows the hrefs). */
    link?: { to: "storage"; label: string };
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

/** The settings key every registry accepts, and the select value that leaves it unset (inherit from the tenant). */
export const DELIVERY_KEY = "delivery_mode";
export const INHERIT = "inherit";

/** What decides which delivery choices are open: the registry's capability, the tenant's default and its storage. */
export interface DeliveryContext {
  /** From the registry itself (edit) or the capability table (create). Undefined while it isn't known: nothing is blocked. */
  capability: DeliveryCapability | undefined;
  /** What a registry with no mode of its own gets. Undefined when it isn't known (no settings:read). */
  inherited: DeliveryMode | undefined;
  /** `none`: no storage configured. `cannot-presign`: storage that can't mint presigned URLs. `unknown`: not readable here. */
  storage: "ready" | "cannot-presign" | "none" | "unknown";
}

const modeName = (mode: DeliveryMode) =>
  mode === "redirect"
    ? t({
        id: "registry-common.settings.delivery-mode-redirect",
        message: "Redirect to storage",
        comment:
          "Option of the delivery mode setting: clients download large files straight from the tenant's object storage.",
      })
    : t({
        id: "registry-common.settings.delivery-mode-proxy",
        message: "Proxy through kurra",
        comment:
          "Option of the delivery mode setting: kurra streams every download itself.",
      });

/** A server sentence with its closing period, so it reads as a sentence next to ours. */
const sentence = (text: string) => (/[.!?]$/.test(text) ? text : `${text}.`);

/**
 * The delivery mode control every registry has, whatever its ecosystem or kind. The server's capability decides what is open:
 * a proxy-only registry gets a control that is shown with its reason, and storage that can't presign closes the redirect option.
 */
export function deliveryField(ctx: DeliveryContext): SettingField {
  const proxyOnly = ctx.capability?.redirect === false;
  const noRedirect = ctx.storage === "none" || ctx.storage === "cannot-presign";
  const base = t({
    id: "registry-common.settings.delivery-mode-help",
    message:
      "Redirect sends a download of a large file straight from storage, so clients must reach the storage endpoint over https and your corporate egress rules must allow it. Metadata and small files still stream through kurra. Changes to this setting are recorded in the audit log.",
    comment:
      "Helper text of the delivery mode setting. Storage means the tenant's object storage. Egress rules are the network rules that decide which outside addresses a client may reach.",
  });
  let help = base;
  let link: { to: "storage"; label: string } | undefined;
  if (proxyOnly) {
    const reason = ctx.capability?.proxy_only_reason;
    help = reason
      ? t({
          id: "registry-common.settings.delivery-mode-proxy-only",
          message: `This registry always streams through kurra. ${{ reason: sentence(reason) }}`,
          comment:
            "Helper text of the delivery mode setting on a registry that can't redirect. The placeholder is the reason, a sentence from the server.",
        })
      : t({
          id: "registry-common.settings.delivery-mode-proxy-only-plain",
          message: "This registry always streams through kurra.",
          comment:
            "Helper text of the delivery mode setting on a registry that can't redirect, when the server gave no reason.",
        });
  } else if (noRedirect) {
    help =
      ctx.storage === "none"
        ? t({
            id: "registry-common.settings.delivery-mode-no-storage",
            message: `${{ base }} Redirect isn't available because this tenant has no object storage yet.`,
            comment:
              "Helper text of the delivery mode setting. The placeholder is the general help sentence. Object storage is the tenant's S3-compatible bucket.",
          })
        : t({
            id: "registry-common.settings.delivery-mode-no-presign",
            message: `${{ base }} Redirect isn't available because this tenant's storage can't create presigned URLs.`,
            comment:
              "Helper text of the delivery mode setting. The placeholder is the general help sentence. A presigned URL is a short-lived download link that storage signs.",
          });
    link = {
      to: "storage",
      label: t({
        id: "registry-common.settings.delivery-mode-storage-link",
        message: "Open object storage",
        comment:
          "Link next to the delivery mode setting that opens the page where the tenant's object storage is set up.",
      }),
    };
  }
  const inherited = ctx.inherited;
  return {
    key: DELIVERY_KEY,
    type: "select",
    label: t({
      id: "registry-common.settings.delivery-mode-label",
      message: "Delivery mode",
      comment:
        "Label of the setting that decides whether kurra streams downloads itself or redirects clients to the tenant's object storage.",
    }),
    help,
    options: [
      {
        value: INHERIT,
        label: inherited
          ? t({
              id: "registry-common.settings.delivery-mode-inherit-current",
              message: `Inherit from tenant (currently: ${{ mode: modeName(inherited) }}) (default)`,
              comment:
                "Option of the delivery mode setting: use the tenant's delivery mode. The placeholder is the tenant's current mode, Proxy through kurra or Redirect to storage.",
            })
          : t({
              id: "registry-common.settings.delivery-mode-inherit",
              message: "Inherit from tenant (default)",
              comment:
                "Option of the delivery mode setting: use the tenant's delivery mode. Shown when the tenant's current mode isn't known.",
            }),
      },
      { value: "proxy", label: modeName("proxy") },
      {
        value: "redirect",
        label: modeName("redirect"),
        disabled: proxyOnly || noRedirect,
      },
    ],
    default: INHERIT,
    unset: INHERIT,
    ...(proxyOnly ? { disabled: true } : {}),
    ...(ctx.capability?.warnings?.length
      ? { notes: ctx.capability.warnings.map(sentence) }
      : {}),
    ...(link ? { link } : {}),
  };
}

/**
 * The settings a person can change for a registry of this ecosystem and kind. The copy is resolved when this is called,
 * so call it while rendering and it follows the active locale. With a delivery context, every registry also gets the
 * delivery mode control, last.
 */
export function settingFields(
  ecosystem: string,
  kind: RegistryKind,
  settings: Record<string, unknown>,
  delivery?: DeliveryContext,
): SettingField[] {
  const own = ecosystemFields(ecosystem, kind, settings);
  return delivery ? [...own, deliveryField(delivery)] : own;
}

/* eslint-disable lingui/no-unlocalized-strings -- distribution names and release numbers, which are product names */
/** The releases offered for the advisory release setting, as OSV writes them (internal/registries/settings.go). */
const OSV_RELEASES = {
  apt: ["Debian:11", "Debian:12", "Debian:13"],
  rpm: [
    "Rocky Linux:8",
    "Rocky Linux:9",
    "Rocky Linux:10",
    "AlmaLinux:8",
    "AlmaLinux:9",
    "AlmaLinux:10",
  ],
} as const;
/* eslint-enable lingui/no-unlocalized-strings */

/**
 * Which release's advisories a distro mirror's packages are checked against. Unset, they aren't checked at all. A release
 * the server already holds that the list doesn't offer (the API accepts any) stays choosable, so saving never drops it.
 */
function osvReleaseField(
  ecosystem: "apt" | "rpm",
  settings: Record<string, unknown>,
): SettingField {
  const offered: string[] = [...OSV_RELEASES[ecosystem]];
  const held = settings.osv_release;
  if (typeof held === "string" && held && !offered.includes(held))
    offered.push(held);
  return {
    key: "osv_release",
    type: "select",
    label: t({
      id: "registry-common.settings.advisory-release-label",
      message: "Advisory release",
      comment:
        "Label of the setting that names the distribution release a Debian or RPM mirror's packages are checked against.",
    }),
    help: t({
      id: "registry-common.settings.advisory-release-help",
      message:
        "Names the release this mirror serves, so its packages are checked against the security advisories for that release. Without one, its packages are not checked against advisories at all. Changes to this setting are recorded in the audit log.",
      comment:
        "Helper text of the advisory release setting. Advisories are published security notices about a package version.",
    }),
    options: [
      {
        value: "none",
        label: t({
          id: "registry-common.settings.advisory-release-none",
          message: "Not set (packages are not checked)",
          comment:
            "Option of the advisory release setting: no release is named, so no advisory check is made.",
        }),
      },
      // The label is the release's own name: a distribution and a number, not text to translate.
      ...offered.map((value) => ({ value, label: value.replace(":", " ") })),
    ],
    default: "none",
    unset: "none",
  };
}

function ecosystemFields(
  ecosystem: string,
  kind: RegistryKind,
  settings: Record<string, unknown>,
): SettingField[] {
  if (kind === "mirror") {
    if (ecosystem === "apt" || ecosystem === "rpm")
      return [osvReleaseField(ecosystem, settings)];
    if (ecosystem === "docker")
      return [
        {
          key: "blob_fetch_mode",
          type: "select",
          label: t({
            id: "registry-common.settings.fetch-mode-label",
            message: "Fetch mode",
            comment:
              "Label of the setting that decides how a Docker mirror gets image layers from its upstream.",
          }),
          help: t({
            id: "registry-common.settings.fetch-mode-help",
            message:
              "Cache first stores a layer, then checks it against policy before serving it. Direct streams the first pull of a layer while it is stored, and skips scanning and policy for that pull. Changes to this setting are recorded in the audit log.",
            comment:
              "Helper text of the fetch mode setting. A layer is one part of a Docker image. Cache first and Direct are the two option names.",
          }),
          options: opts(
            [
              "cache_first",
              t({
                id: "registry-common.settings.fetch-mode-cache-first",
                message: "Cache first (default)",
                comment:
                  "Option of the fetch mode setting: store the layer before serving it.",
              }),
            ],
            [
              "direct",
              t({
                id: "registry-common.settings.fetch-mode-direct",
                message: "Direct (skips scanning and policy)",
                comment:
                  "Option of the fetch mode setting: stream the layer from the upstream. It skips checks, which the label must say.",
              }),
            ],
          ),
          default: "cache_first",
        },
      ];
    if (ecosystem === "terraform")
      return [
        {
          key: "module_passthrough",
          type: "select",
          label: t({
            id: "registry-common.settings.module-sources-label",
            message: "Module sources kurra can't cache",
            comment:
              "Label of the setting for Terraform modules whose source is not a plain archive, such as a git repository.",
          }),
          help: t({
            id: "registry-common.settings.module-sources-help",
            message:
              "Terraform fetches a module whose source is git, hg, s3, gcs or a subdirectory from its own host, so kurra can't cache it. You can let the client fetch it, or have kurra refuse it so that every module comes through kurra.",
            comment:
              "Helper text of the setting for Terraform modules kurra can't cache. git, hg, s3 and gcs are source types and stay as written.",
          }),
          options: opts(
            [
              "allow",
              t({
                id: "registry-common.settings.module-sources-client",
                message: "Let the client fetch it (default)",
                comment:
                  "Option: hand the module source to the Terraform client, which fetches it from its own host.",
              }),
            ],
            [
              "block",
              t({
                id: "registry-common.settings.module-sources-refuse",
                message: "Refuse it",
                comment:
                  "Option: kurra answers with an error for a module source it can't cache.",
              }),
            ],
          ),
          default: "allow",
        },
      ];
    if (ecosystem === "helm" && settings.oci !== true)
      return [
        {
          key: "merge_pruned_versions",
          type: "switch",
          label: t({
            id: "registry-common.settings.keep-pruned-label",
            message: "Keep versions the upstream pruned",
            comment:
              "Label of the switch on a Helm mirror. Pruned means the upstream removed the version from its index.",
          }),
          help: t({
            id: "registry-common.settings.keep-pruned-help",
            message:
              "Lists cached chart versions that the upstream's index no longer includes. Changes to this setting are recorded in the audit log.",
            comment: "Helper text of the keep pruned versions switch.",
          }),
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
          label: t({
            id: "registry-common.settings.attestations-label",
            message: "Attestations (PEP 740)",
            comment:
              "Label of the setting for PyPI attestations. PEP 740 is the PyPI standard that defines them and stays as written.",
          }),
          help: t({
            id: "registry-common.settings.attestations-help",
            message:
              "Sets what kurra does with the attestations that an upload carries. Require valid refuses an upload whose attestation is missing or doesn't verify. It shows that a bundle verifies, not who published it.",
            comment: "Helper text of the PyPI attestations setting.",
          }),
          options: opts(
            [
              "accept",
              t({
                id: "registry-common.settings.attestations-accept",
                message: "Accept and verify (default)",
                comment: "Option of the PyPI attestations setting.",
              }),
            ],
            [
              "ignore",
              t({
                id: "registry-common.settings.attestations-ignore",
                message: "Ignore",
                comment:
                  "Option of the PyPI attestations setting: kurra drops them and verifies nothing.",
              }),
            ],
            [
              "require-valid",
              t({
                id: "registry-common.settings.attestations-require",
                message: "Require valid",
                comment:
                  "Option of the PyPI attestations setting: refuse an upload without a valid attestation.",
              }),
            ],
          ),
          default: "accept",
        },
      ];
    case "maven":
      return [
        {
          key: "version_policy",
          type: "select",
          label: t({
            id: "registry-common.settings.version-policy-label",
            message: "Version policy",
            comment:
              "Label of the setting for which Maven versions are accepted.",
          }),
          help: t({
            id: "registry-common.settings.version-policy-help",
            message:
              "A releases-only registry rejects -SNAPSHOT versions. A snapshots-only registry rejects every other version.",
            comment:
              "Helper text of the Maven version policy setting. -SNAPSHOT is a Maven version suffix and stays as written.",
          }),
          options: opts(
            [
              "mixed",
              t({
                id: "registry-common.settings.version-policy-mixed",
                message: "Releases and snapshots (default)",
                comment: "Option of the Maven version policy setting.",
              }),
            ],
            [
              "release",
              t({
                id: "registry-common.settings.version-policy-release",
                message: "Releases only",
                comment: "Option of the Maven version policy setting.",
              }),
            ],
            [
              "snapshot",
              t({
                id: "registry-common.settings.version-policy-snapshot",
                message: "Snapshots only",
                comment: "Option of the Maven version policy setting.",
              }),
            ],
          ),
          default: "mixed",
        },
        {
          key: "signature_policy",
          type: "select",
          label: t({
            id: "registry-common.settings.signature-policy-label",
            message: "Signature policy",
            comment:
              "Label of the setting for how a Maven registry treats detached signatures.",
          }),
          help: t({
            id: "registry-common.settings.signature-policy-help",
            message:
              "Verify checks deployed .asc signatures against the registered signing keys. Require also withholds a version until every file has a valid signature. kurra never signs.",
            comment:
              "Helper text of the Maven signature policy setting. .asc is a file extension and stays as written.",
          }),
          options: opts(
            [
              "verify",
              t({
                id: "registry-common.settings.signature-policy-verify",
                message: "Verify (default)",
                comment: "Option of the Maven signature policy setting.",
              }),
            ],
            [
              "require",
              t({
                id: "registry-common.settings.signature-policy-require",
                message: "Require",
                comment:
                  "Option of the Maven signature policy setting: withhold a version until every file has a valid signature.",
              }),
            ],
          ),
          default: "verify",
        },
      ];
    case "rpm":
      return [signing("repomd.xml")];
    case "apk":
      return [signing("APKINDEX")];
    case "apt":
      return [
        signing(
          t({
            id: "registry-common.settings.signing-apt-file",
            message: "Release file",
            comment:
              "Name of the file an apt repository publishes to describe its packages. Used inside the repository signing help text.",
          }),
        ),
        {
          key: "valid_until_days",
          type: "int",
          label: t({
            id: "registry-common.settings.release-validity-label",
            message: "Release validity",
            comment:
              "Label of the setting for how long an apt Release file stays valid.",
          }),
          help: t({
            id: "registry-common.settings.release-validity-help",
            message:
              "Adds a Valid-Until date to every Release file, this many days after its date. A repository that stops being re-signed then stops being trusted. Leave it empty for no expiry.",
            comment:
              "Helper text of the release validity setting. Valid-Until and Release are apt field and file names and stay as written.",
          }),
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
          label: t({
            id: "registry-common.settings.gc-grace-label",
            message: "Garbage collection grace period",
            comment:
              "Label of the setting for how long a Docker or Helm registry keeps blobs that nothing refers to.",
          }),
          help: t({
            id: "registry-common.settings.gc-grace-help",
            message:
              "Hours that kurra keeps a blob that nothing refers to, so that a push still under way can refer to it. From 1 to 720 hours. The default is 24.",
            comment:
              "Helper text of the garbage collection grace period setting. A blob is one stored part of an image or chart.",
          }),
          min: 1,
          max: 720,
          default: 24,
        },
        {
          key: "untagged_retention_days",
          type: "int",
          label: t({
            id: "registry-common.settings.untagged-retention-label",
            message: "Untagged manifest retention",
            comment:
              "Label of the setting for how long manifests that no tag points to are kept.",
          }),
          help: t({
            id: "registry-common.settings.untagged-retention-help",
            message:
              "Removes manifests that no tag, index or subject keeps once they were first pushed this many days ago. Leave it empty to keep them.",
            comment:
              "Helper text of the untagged manifest retention setting. A manifest describes one image or chart version.",
          }),
          min: 1,
          max: 3650,
          default: null,
        },
      ];
    default:
      return [];
  }
}

const signing = (file: string): SettingField => ({
  key: "signing",
  type: "select",
  label: t({
    id: "registry-common.settings.signing-label",
    message: "Repository signing",
    comment: "Label of the setting for how a repository's index is signed.",
  }),
  help: t({
    id: "registry-common.settings.signing-help",
    message: `With tenant signing, kurra holds back a new ${file} until you upload a signature of it that verifies against a registered signing key. kurra never signs. With none, it serves the file unsigned at once.`,
    comment:
      "Helper text of the repository signing setting. The placeholder is the name of the index file, such as repomd.xml or APKINDEX, or the words Release file.",
  }),
  options: opts(
    [
      "none",
      t({
        id: "registry-common.settings.signing-none",
        message: "None (default)",
        comment: "Option of the repository signing setting: no signature.",
      }),
    ],
    [
      "tenant",
      t({
        id: "registry-common.settings.signing-tenant",
        message: "Signed by your tenant",
        comment:
          "Option of the repository signing setting: the tenant uploads a signature.",
      }),
    ],
  ),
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
  const trimmed = v.trim();
  if (!trimmed) return null;
  if (!/^\d+$/.test(trimmed)) return "invalid";
  const n = Number(trimmed);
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
      const trimmed = String(input).trim();
      if (trimmed) next[f.key] = Number(trimmed);
      else delete next[f.key];
    } else if (f.type === "select" && input === f.unset) delete next[f.key];
    else next[f.key] = input;
  }
  return changed ? next : undefined;
}
