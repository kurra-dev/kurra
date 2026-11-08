// The per-ecosystem settings the pages edit (internal/registries/settings.go). Other keys of a registry's settings (the
// apt origin and label, which apt asks to confirm when they change) are carried through untouched: PATCH replaces the whole object.
// A key the server has no setting of for the registry's ecosystem and kind is dropped instead, because the server refuses it.
import { t } from "@lingui/core/macro";

import type {
  DeliveryCapability,
  DeliveryMode,
  Registry,
  RegistryKind,
} from "../../lib/types-registries";
import settingKeys from "./setting-keys.gen.json";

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
    /** Shown inside the field after the number. */
    unit: string;
    /** Shown while the field is empty, for a setting whose empty value means something. */
    placeholder?: string;
    /** Unset (empty) is a valid value that means "off"/"default": the key is then removed. */
    default: number | null;
  })
  | (Base & {
    /** Free-form entries, for values that aren't a fixed set. */
    type: "list";
    /** What the server accepts for one entry, so a bad one is refused as it is typed. */
    pattern: RegExp;
    /** Said under the field when an entry doesn't match `pattern`. */
    invalid: string;
    placeholder: string;
  })
  | (Base & {
    /** Several of a fixed set. Empty means the key is not set and the server applies its default. */
    type: "choices";
    options: readonly SettingOption[];
  });

const daysUnit = () =>
  t({
    id: "registry-common.settings.unit-days",
    message: "days",
    comment: "Unit shown inside a setting measured in days. Lowercase, plural.",
  });
const hoursUnit = () =>
  t({
    id: "registry-common.settings.unit-hours",
    message: "hours",
    comment:
      "Unit shown inside a setting measured in hours. Lowercase, plural.",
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
      message: "Proxy through Kurra",
      comment:
        "Option of the delivery mode setting: Kurra streams every download itself.",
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
      "Redirect sends a download of a large file straight from storage, so clients must reach the storage endpoint via the public endpoint and your corporate egress rules must allow it. Metadata and small files still stream through Kurra.",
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
        message: `This registry always streams through Kurra. ${{ reason: sentence(reason) }}`,
        comment:
          "Helper text of the delivery mode setting on a registry that can't redirect. The placeholder is the reason, a sentence from the server.",
      })
      : t({
        id: "registry-common.settings.delivery-mode-proxy-only-plain",
        message: "This registry always streams through Kurra.",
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
          message: `${{ base }} Redirect isn't available because this tenant's bucket has no public endpoint.`,
          comment:
            "Helper text of the delivery mode setting. The placeholder is the general help sentence. The public endpoint is the address clients reach storage at.",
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
        "Label of the setting that decides whether Kurra streams downloads itself or redirects clients to the tenant's object storage.",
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
              "Option of the delivery mode setting: use the tenant's delivery mode. The placeholder is the tenant's current mode, Proxy through Kurra or Redirect to storage.",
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
  apt: [
    "Debian:11",
    "Debian:12",
    "Debian:13",
    "Ubuntu:20.04:LTS",
    "Ubuntu:22.04:LTS",
    "Ubuntu:24.04:LTS",
    "Ubuntu:Pro:18.04:LTS",
    "Ubuntu:Pro:20.04:LTS",
    "Ubuntu:Pro:22.04:LTS",
    "Ubuntu:Pro:24.04:LTS",
  ],
  rpm: [
    "Rocky Linux:8",
    "Rocky Linux:9",
    "Rocky Linux:10",
    "AlmaLinux:8",
    "AlmaLinux:9",
    "AlmaLinux:10",
    "openSUSE:Leap 15.6",
    "openSUSE:Leap 16.0",
    "openSUSE:Tumbleweed",
    "SUSE:Linux Enterprise Module for Basesystem 15 SP6",
    "SUSE:Linux Enterprise Module for Basesystem 15 SP7",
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
      ...offered.map((value) => ({ value, label: value.replaceAll(":", " ") })),
    ],
    default: "none",
    unset: "none",
  };
}

/** Example entries shown in an empty list field: names that are not translated. */
const HINTS = {
  chartHost: "charts.example.com",
  branch: "v3.20",
  publisher: "https://github.com/acme/*",
} as const;

/** A signer pattern the way the server reads it: not blank, at most 256 characters. */
const SIGNER_PATTERN = /^[\s\S]{1,256}$/;

/** Chart hosts the way the server reads them: lowercased, with an optional port and no scheme or path. */
const CHART_HOST = /^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?(:[0-9]{1,5})?$/i;
const APK_NAME = /^[a-z0-9][a-z0-9._-]{0,31}$/;

/**
 * The fixed sets behind the choice fields: Alpine's repositories, and the architecture names Alpine and Debian
 * publish for. Their names are not translated. The API takes any name of the right shape, so a value held that the
 * set doesn't list stays choosable and saving never drops it.
 */
const APK_REPOSITORIES = ["main", "community", "testing"] as const;
const APK_ARCHITECTURES = [
  "x86_64",
  "x86",
  "aarch64",
  "armv7",
  "armhf",
  "ppc64le",
  "s390x",
  "riscv64",
  "loongarch64",
] as const;
const APT_ARCHITECTURES = [
  "amd64",
  "arm64",
  "armel",
  "armhf",
  "i386",
  "ppc64el",
  "riscv64",
  "s390x",
] as const;

/** The entries a settings key holds, as strings. */
const heldList = (settings: Record<string, unknown>, key: string) => {
  const raw = settings[key];
  return Array.isArray(raw)
    ? raw.filter((e): e is string => typeof e === "string")
    : [];
};

const choicesOf = (
  offered: readonly string[],
  settings: Record<string, unknown>,
  key: string,
): SettingOption[] =>
  [
    ...offered,
    ...heldList(settings, key).filter((v) => !offered.includes(v)),
  ].map((value) => ({ value, label: value }));

const chartHostsField = (): SettingField => ({
  key: "chart_hosts",
  type: "list",
  pattern: CHART_HOST,
  placeholder: HINTS.chartHost,
  label: t({
    id: "registry-common.settings.chart-hosts-label",
    message: "Other chart hosts",
    comment:
      "Label of the list on a Helm mirror of hosts, besides the upstream's own, that the mirror may download charts from.",
  }),
  help: t({
    id: "registry-common.settings.chart-hosts-help",
    message:
      "Chart download links in the upstream's index that point at another host are only fetched when that host is listed here. Enter a host with an optional port, with no scheme or path. Changes to this setting are recorded in the audit log.",
    comment:
      "Helper text of the other chart hosts list. A chart is a Helm package. The index is the upstream's list of its charts.",
  }),
  invalid: t({
    id: "registry-common.settings.chart-hosts-invalid",
    message:
      "Enter a host such as charts.example.com or charts.example.com:8443, with no scheme or path.",
    comment:
      "Error under the other chart hosts list for an entry that is not a host name with an optional port. The examples stay as written.",
  }),
});

const aptArchitecturesField = (
  settings: Record<string, unknown>,
): SettingField => ({
  key: "architectures",
  type: "choices",
  options: choicesOf(APT_ARCHITECTURES, settings, "architectures"),
  label: t({
    id: "registry-common.settings.apt-architectures-label",
    message: "Architectures",
    comment:
      "Label of the list of CPU architectures an apt registry declares in every suite.",
  }),
  help: t({
    id: "registry-common.settings.apt-architectures-help",
    message:
      "Every suite declares these architectures and gets an index for each, even before a package of that architecture is listed in it. With none selected, a suite declares only the architectures of the packages it lists.",
    comment:
      "Helper text of the apt architectures list. A suite is one release line of an apt repository. An index is the file that lists the packages of one architecture.",
  }),
});

const apkBranchesField = (): SettingField => ({
  key: "branches",
  type: "list",
  pattern: APK_NAME,
  placeholder: HINTS.branch,
  label: t({
    id: "registry-common.settings.apk-branches-label",
    message: "Branches",
    comment:
      "Label of the list of Alpine branches an apk mirror serves, such as v3.20 or edge.",
  }),
  help: t({
    id: "registry-common.settings.apk-branches-help",
    message:
      "The Alpine branches this mirror serves. Leave it empty to serve any branch.",
    comment:
      "Helper text of the apk branches list. Alpine is the Linux distribution and a branch is one of its releases.",
  }),
  invalid: t({
    id: "registry-common.settings.apk-branches-invalid",
    message: "Enter a lowercase branch name such as v3.20 or edge.",
    comment:
      "Error under the apk branches list for an invalid entry. The examples stay as written.",
  }),
});

const apkRepositoriesField = (
  kind: RegistryKind,
  settings: Record<string, unknown>,
): SettingField => ({
  key: "repositories",
  type: "choices",
  options: choicesOf(APK_REPOSITORIES, settings, "repositories"),
  label: t({
    id: "registry-common.settings.apk-repositories-label",
    message: "Repositories",
    comment:
      "Label of the list of repositories, such as main or community, of an apk registry.",
  }),
  help:
    kind === "mirror"
      ? t({
        id: "registry-common.settings.apk-repositories-help-mirror",
        message:
          "The repositories this mirror serves. With none selected, it serves any repository.",
        comment: "Helper text of the repositories list of an apk mirror.",
      })
      : t({
        id: "registry-common.settings.apk-repositories-help-hosted",
        message:
          "The repositories this registry has. With none selected, it has main only.",
        comment:
          "Helper text of the repositories list of a hosted apk registry. main is a repository name and stays as written.",
      }),
});

const apkArchitecturesField = (
  kind: RegistryKind,
  settings: Record<string, unknown>,
): SettingField => ({
  key: "architectures",
  type: "choices",
  options: choicesOf(APK_ARCHITECTURES, settings, "architectures"),
  label: t({
    id: "registry-common.settings.apk-architectures-label",
    message: "Architectures",
    comment:
      "Label of the list of CPU architectures an apk registry serves or accepts.",
  }),
  help:
    kind === "mirror"
      ? t({
        id: "registry-common.settings.apk-architectures-help-mirror",
        message:
          "The architectures this mirror serves. With none selected, it serves any architecture.",
        comment: "Helper text of the architectures list of an apk mirror.",
      })
      : t({
        id: "registry-common.settings.apk-architectures-help-hosted",
        message:
          "The architectures this registry accepts and indexes. With none selected, it uses x86_64 and aarch64.",
        comment:
          "Helper text of the architectures list of a hosted apk registry. x86_64 and aarch64 are architecture names and stay as written.",
      }),
});

export const ATTESTATION_PUBLISHERS_KEY = "attestation_publishers";

// The signers a hosted PyPI, npm or Maven registry accepts a bundle from. Empty
// accepts any signer.
const attestationPublishersField = (): SettingField => ({
  key: ATTESTATION_PUBLISHERS_KEY,
  type: "list",
  pattern: SIGNER_PATTERN,
  placeholder: HINTS.publisher,
  label: t({
    id: "registry-common.settings.publishers-label",
    message: "Allowed publishers",
    comment:
      "Label of the list of signers a hosted registry accepts provenance bundles from.",
  }),
  help: t({
    id: "registry-common.settings.publishers-help",
    message:
      "Patterns matched against the workflow that signed the bundle, for example https://github.com/acme/*. A bundle from anyone else is recorded as failed, and refused under Require valid. Leave it empty to accept any publisher.",
    comment:
      "Helper text of the allowed publishers list. A bundle is a Sigstore attestation of a published file. Require valid is a policy option and keeps the same name as that option. The example address stays as written.",
  }),
  invalid: t({
    id: "registry-common.settings.publishers-invalid",
    message:
      "Enter a pattern of 256 characters or fewer, such as https://github.com/acme/*.",
    comment:
      "Error under the allowed publishers list for an entry that is too long. The example stays as written.",
  }),
});

// The attestations policy of a hosted PyPI, npm or Maven registry: the same
// three options, with the label and help of each ecosystem's own bundle.
const attestationsField = (label: string, help: string): SettingField => ({
  key: "attestations",
  type: "select",
  label,
  help,
  options: opts(
    [
      "accept",
      t({
        id: "registry-common.settings.attestations-accept",
        message: "Accept and verify (default)",
        comment:
          "Option of the attestations setting of a hosted PyPI, npm or Maven registry.",
      }),
    ],
    [
      "ignore",
      t({
        id: "registry-common.settings.attestations-ignore",
        message: "Ignore",
        comment:
          "Option of the attestations setting of a hosted PyPI, npm or Maven registry: Kurra drops them and verifies nothing.",
      }),
    ],
    [
      "require-valid",
      t({
        id: "registry-common.settings.attestations-require",
        message: "Require valid",
        comment:
          "Option of the attestations setting of a hosted PyPI, npm or Maven registry: refuse a publish without a valid attestation.",
      }),
    ],
  ),
  default: "accept",
});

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
              "Each layer is fetched once, stored and checked against policy before it is served. Direct mode is retired: a mirror that chose it is served the same way, and reports Cache first.",
            comment:
              "Helper text of the fetch mode setting. A layer is one part of a Docker image. Cache first is the only option name; Direct is the name of a mode that no longer exists.",
          }),
          options: opts([
            "cache_first",
            t({
              id: "registry-common.settings.fetch-mode-cache-first",
              message: "Cache first",
              comment:
                "Option of the fetch mode setting, its only one: store and check the layer before serving it.",
            }),
          ]),
          default: "cache_first",
        },
        {
          key: "build_info",
          type: "select",
          label: t({
            id: "registry-common.settings.build-info-label",
            message: "Build info",
            comment:
              "Label of the setting that decides how a Docker mirror reads the build provenance an image publishes: its Dockerfile, source and the images it was built from.",
          }),
          help: t({
            id: "registry-common.settings.build-info-help",
            message:
              "Reads the build provenance an image publishes (its Dockerfile, source and the images it was built from) for the package page. Automatic reads only what clients already pulled when the upstream is Docker Hub without a credential, so the shared anonymous pull limit is not touched, and fetches from the upstream otherwise.",
            comment:
              "Helper text of the build info setting. Docker Hub limits anonymous pulls per address, and fetching provenance counts as a pull.",
          }),
          options: opts(
            [
              "auto",
              t({
                id: "registry-common.settings.build-info-auto",
                message: "Automatic",
                comment:
                  "Option of the build info setting: decide by upstream (only what clients pulled for Docker Hub without a credential, fetch otherwise).",
              }),
            ],
            [
              "fetch",
              t({
                id: "registry-common.settings.build-info-fetch",
                message: "Fetch from the upstream",
                comment:
                  "Option of the build info setting: fetch the provenance from the upstream when no client has pulled it.",
              }),
            ],
            [
              "cache",
              t({
                id: "registry-common.settings.build-info-cache",
                message: "Only what clients pulled",
                comment:
                  "Option of the build info setting: read the provenance only when a client's pull already brought it through the mirror, never fetching it.",
              }),
            ],
            [
              "off",
              t({
                id: "registry-common.settings.build-info-off",
                message: "Off",
                comment:
                  "Option of the build info setting: never read build provenance.",
              }),
            ],
          ),
          default: "auto",
        },
      ];
    if (ecosystem === "terraform")
      return [
        {
          key: "module_passthrough",
          type: "select",
          label: t({
            id: "registry-common.settings.module-sources-label",
            message: "Module sources Kurra can't cache",
            comment:
              "Label of the setting for Terraform modules whose source is not a plain archive, such as a git repository.",
          }),
          help: t({
            id: "registry-common.settings.module-sources-help",
            message:
              "Terraform fetches a module whose source is git, hg, s3, gcs or a subdirectory from its own host, so Kurra can't cache it. You can let the client fetch it, or have Kurra refuse it so that every module comes through Kurra.",
            comment:
              "Helper text of the setting for Terraform modules Kurra can't cache. git, hg, s3 and gcs are source types and stay as written.",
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
                  "Option: Kurra answers with an error for a module source it can't cache.",
              }),
            ],
          ),
          default: "allow",
        },
      ];
    if (ecosystem === "apk")
      return [
        apkBranchesField(),
        apkRepositoriesField(kind, settings),
        apkArchitecturesField(kind, settings),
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
        chartHostsField(),
      ];
    return [];
  }
  switch (ecosystem) {
    case "pypi":
      return [
        attestationsField(
          t({
            id: "registry-common.settings.attestations-label",
            message: "Attestations (PEP 740)",
            comment:
              "Label of the setting for PyPI attestations. PEP 740 is the PyPI standard that defines them and stays as written.",
          }),
          t({
            id: "registry-common.settings.attestations-help",
            message:
              "Sets what Kurra does with the attestations that an upload carries. Require valid refuses an upload whose attestation is missing or doesn't verify. Without allowed publishers, it doesn't check who signed the bundle.",
            comment: "Helper text of the PyPI attestations setting.",
          }),
        ),
        attestationPublishersField(),
      ];
    case "npm":
      return [
        attestationsField(
          t({
            id: "registry-common.settings.npm-provenance-label",
            message: "Provenance",
            comment:
              "Label of the setting for the Sigstore provenance bundle of an npm publish.",
          }),
          t({
            id: "registry-common.settings.npm-provenance-help",
            message:
              "Sets what Kurra does with the provenance bundle that npm publish --provenance sends. Require valid refuses a publish whose bundle is missing or doesn't verify. Without allowed publishers, it doesn't check who signed the bundle.",
            comment:
              "Helper text of the npm provenance setting. npm publish --provenance is a command and stays as written.",
          }),
        ),
        attestationPublishersField(),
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
              "Verify checks deployed .asc signatures against the registered signing keys. Require also withholds a version until every file has a valid signature. Kurra never signs.",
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
        attestationsField(
          t({
            id: "registry-common.settings.maven-provenance-label",
            message: "Provenance",
            comment:
              "Label of the setting for the Sigstore bundles deployed beside the files of a Maven version.",
          }),
          t({
            id: "registry-common.settings.maven-provenance-help",
            message:
              "Sets what Kurra does with the .sigstore.json bundles deployed beside files. Require valid also withholds a version until every file has a bundle that verifies. Without allowed publishers, it doesn't check who signed the bundle.",
            comment:
              "Helper text of the Maven provenance setting. .sigstore.json is a file extension and stays as written.",
          }),
        ),
        attestationPublishersField(),
      ];
    case "rpm":
      return [signing("repomd.xml")];
    case "apk":
      return [
        signing("APKINDEX"),
        apkRepositoriesField(kind, settings),
        apkArchitecturesField(kind, settings),
      ];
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
        aptArchitecturesField(settings),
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
              "Adds a Valid-Until date to every Release file, this many days after its date, from 1 to 365. A repository that stops being re-signed then stops being trusted. Leave it empty for no expiry.",
            comment:
              "Helper text of the release validity setting. Valid-Until and Release are apt field and file names and stay as written.",
          }),
          min: 1,
          max: 365,
          unit: daysUnit(),
          placeholder: t({
            id: "registry-common.settings.release-validity-placeholder",
            message: "No expiry",
            comment:
              "Shown in the empty release validity field: with no number, Release files never expire.",
          }),
          default: null,
        },
      ];
    case "docker":
      return gcFields();
    case "helm":
      return [
        {
          key: "signature_policy",
          type: "select",
          label: t({
            id: "registry-common.settings.helm-provenance-label",
            message: "Provenance policy",
            comment:
              "Label of the setting for how a hosted Helm registry treats the provenance file (.prov) of a chart.",
          }),
          help: t({
            id: "registry-common.settings.helm-provenance-help",
            message:
              "Checks a chart's .prov file against the registry's signing keys. Verify refuses a chart whose file doesn't verify, and accepts one unchecked while no key is registered. Require also refuses a chart without a verified file.",
            comment:
              "Helper text of the Helm provenance policy setting. .prov is a file extension and stays as written.",
          }),
          options: opts(
            [
              "verify",
              t({
                id: "registry-common.settings.helm-provenance-verify",
                message: "Verify (default)",
                comment: "Option of the Helm provenance policy setting.",
              }),
            ],
            [
              "require",
              t({
                id: "registry-common.settings.helm-provenance-require",
                message: "Require",
                comment:
                  "Option of the Helm provenance policy setting: refuse a chart that has no provenance file that verified.",
              }),
            ],
          ),
          default: "verify",
        },
        ...gcFields(),
      ];
    default:
      return [];
  }
}

const gcFields = (): SettingField[] => [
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
        "Hours that Kurra keeps a blob that nothing refers to, so that a push still under way can refer to it. From 1 to 720 hours. The default is 24.",
      comment:
        "Helper text of the garbage collection grace period setting. A blob is one stored part of an image or chart.",
    }),
    min: 1,
    max: 720,
    unit: hoursUnit(),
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
        "Removes manifests that no tag, index or subject keeps once they were first pushed this many days ago, from 1 to 3,650. Leave it empty to keep them.",
      comment:
        "Helper text of the untagged manifest retention setting. A manifest describes one image or chart version.",
    }),
    min: 1,
    max: 3650,
    unit: daysUnit(),
    placeholder: t({
      id: "registry-common.settings.untagged-retention-placeholder",
      message: "Kept for ever",
      comment:
        "Shown in the empty untagged manifest retention field: with no number, untagged manifests are never removed.",
    }),
    default: null,
  },
];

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
    message: `With tenant signing, Kurra holds back a new ${file} until you upload a signature of it that verifies against a registered signing key. Kurra never signs. With none, it serves the file unsigned at once.`,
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

/** The current value of a field as the form shows it: a string for select and int ("" for unset), a boolean for switch, the entries for a list. */
export function fieldValue(
  settings: Record<string, unknown>,
  field: SettingField,
): string | boolean | readonly string[] {
  const raw = settings[field.key];
  if (field.type === "list" || field.type === "choices")
    return heldList(settings, field.key);
  if (field.type === "switch")
    return typeof raw === "boolean" ? raw : field.default;
  if (field.type === "select")
    return typeof raw === "string" && raw ? raw : field.default;
  if (typeof raw === "number") return String(raw);
  return field.default === null ? "" : String(field.default);
}

/** What the form submitted for a field, "" for an unset int. */
export type FieldInput = string | boolean | readonly string[];

/** Whether `entry` is something a list field's server accepts; the entry is trimmed first. */
export function validListEntry(field: SettingField, entry: string): boolean {
  if (field.type !== "list") return true;
  return field.pattern.test(entry.trim());
}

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
 * The keys the server accepts in the settings of a registry of this ecosystem and kind, besides the delivery mode
 * (setting-keys.gen.json, written from internal/registries.SettingKeys). Undefined for a pair it does not list.
 */
function acceptedKeys(
  ecosystem: string,
  kind: RegistryKind,
): ReadonlySet<string> | undefined {
  const byKind: Record<string, readonly string[]> | undefined = (
    settingKeys as Record<string, Record<string, readonly string[]>>
  )[ecosystem];
  const keys = byKind?.[kind];
  return keys ? new Set(keys) : undefined;
}

/**
 * The settings object to send: the registry's own with every edited field applied. An int left empty removes its key (the
 * server then uses the default or "off"), and so does an emptied list. A stored key the server no longer accepts for this
 * ecosystem and kind is left out, so it cannot make the save fail. Returns undefined when nothing changed, so the PATCH leaves settings alone.
 */
export function mergeSettings(
  registry: Registry,
  fields: readonly SettingField[],
  inputs: Readonly<Record<string, FieldInput>>,
): Record<string, unknown> | undefined {
  const next: Record<string, unknown> = { ...registry.settings };
  const accepted = acceptedKeys(registry.ecosystem, registry.kind);
  if (accepted)
    for (const key of Object.keys(next))
      if (key !== DELIVERY_KEY && !accepted.has(key)) delete next[key];
  let changed = false;
  for (const f of fields) {
    const input = inputs[f.key];
    if (input === undefined) continue;
    const before = fieldValue(registry.settings, f);
    if (f.type === "list" || f.type === "choices") {
      const entries = (input as readonly string[])
        .map((e) => e.trim())
        .filter(Boolean);
      const held = before as readonly string[];
      // Choices have no order of their own: the same set is no change.
      const same =
        f.type === "choices"
          ? entries.length === held.length &&
          entries.every((e) => held.includes(e))
          : entries.length === held.length &&
          entries.every((e, i) => e === held[i]);
      if (same) continue;
      changed = true;
      if (entries.length > 0) next[f.key] = entries;
      else delete next[f.key];
      continue;
    }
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

/**
 * Whether saving `inputs` lets the registry accept bundles from more signers than it does now: a pattern the list did not
 * have is added to a list that has some, or the list is cleared (an empty list accepts every signer, so a first entry
 * narrows it). The same rule the Policies screen applies to a tenant's list.
 */
export function widensPublishers(
  registry: Registry,
  fields: readonly SettingField[],
  inputs: Readonly<Record<string, FieldInput>>,
): boolean {
  const field = fields.find((f) => f.key === ATTESTATION_PUBLISHERS_KEY);
  const input = inputs[ATTESTATION_PUBLISHERS_KEY];
  if (field?.type !== "list" || !Array.isArray(input)) return false;
  const was = fieldValue(registry.settings, field) as readonly string[];
  const now = (input as readonly string[]).map((e) => e.trim()).filter(Boolean);
  if (was.length === 0) return false;
  return now.length === 0 || now.some((p) => !was.includes(p));
}
