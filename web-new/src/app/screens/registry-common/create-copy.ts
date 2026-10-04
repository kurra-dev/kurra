// Copy of the shared Add dialog, per kind. No literal text lives in the components.
import type { RegistryKind } from "../../lib/types-registries";
import { NAME_MAX, SLUG_MAX, type FieldProblem } from "./registry-model";

export interface CreateCopy {
  title: string;
  description: string;
  submit: string;
  created: (name: string) => string;
  failed: (reason: string) => string;
  licenseReason: string;
}

const shared = {
  ecosystemLabel: "Ecosystem",
  ecosystemHelpPath: (url: string) => `Clients will use ${url}`,
  nameLabel: "Name",
  nameDescription: "How it is listed. Leave empty to use the slug.",
  nameTooLong: `Use at most ${NAME_MAX} characters.`,
  slugLabel: "Slug",
  slugDescription: (url: string) =>
    `Clients will use ${url}. It can't be changed and is never reused, even if you remove the registry.`,
  slugTaken:
    "That slug is already used by a registry of this tenant, or was used by one that was removed. Slugs are never reused.",
  retentionLabel: "Retention",
  retentionUnit: "days",
  reasonFallback: "Try again.",
  scope: (tenant: string) => `Tenant ${tenant}`,
  slugProblem: (p: Exclude<FieldProblem, null>, hostname: boolean): string => {
    switch (p) {
      case "required":
        return "Enter a slug.";
      case "too-long":
        return `Use at most ${SLUG_MAX} characters.`;
      case "hyphen-edge":
        return "A slug can't start or end with a hyphen.";
      case "punycode":
        return "A slug can't start with xn--.";
      case "hyphen-pair":
        return "A slug can't have hyphens in its third and fourth positions.";
      case "reserved":
        return "That name is reserved by the platform. Choose another.";
      default:
        return hostname
          ? "Use lowercase letters, digits and hyphens: it becomes the first label of the registry's hostname."
          : "Use lowercase letters, digits and hyphens only.";
    }
  },
} as const;

export const createMessages = {
  ...shared,
  mirror: {
    title: "Add mirror",
    description:
      "Choose what to mirror, name it and say where it pulls from. kurra caches what clients pull through it.",
    submit: "Add mirror",
    created: (name: string) => `Added mirror ${name}`,
    failed: (reason: string) => `Couldn't add the mirror. ${reason}`,
    licenseReason: "",
  } satisfies CreateCopy,
  hosted: {
    title: "Create hosted registry",
    description:
      "kurra stores and serves what your clients publish to it, from this tenant's bucket. Choose the ecosystem and a slug.",
    submit: "Create registry",
    created: (name: string) => `Created hosted registry ${name}`,
    failed: (reason: string) =>
      `Couldn't create the hosted registry. ${reason}`,
    licenseReason:
      "Hosted registries are not included in this plan. Ask an organization owner to upgrade.",
  } satisfies CreateCopy,

  // Mirror-only fields.
  upstreamUrlLabel: "Upstream URL",
  upstreamUrlDescription:
    "The registry this mirror pulls from, for example https://registry.npmjs.org. It must be a public, resolvable address.",
  upstreamUrlRequired: "Enter the upstream URL.",
  upstreamUrlInvalid:
    "Use an absolute http or https URL with no username or password.",
  upstreamUrlTooLong: "Use at most 2048 characters.",
  privateNetwork:
    "kurra only fetches from public addresses: loopback, link-local and private networks are refused, and the host must resolve.",
  privateNetworkLink: "Allow a private network in organization settings",
  privateNetworkPlain:
    "An organization admin can allow a private network range with the private-network allowlist (Enterprise).",
  credentialLabel: "Credential",
  credentialNone: "None (anonymous)",
  credentialDescription:
    "How kurra signs in to the upstream. Add or change credentials under Credentials.",
  credentialHidden:
    "Listing credentials needs credentials:read. Create the mirror now and attach one later, or ask an admin.",
  credentialsLink: "Manage credentials",
  credentialGone:
    "That credential no longer exists in this tenant. Choose another.",

  // Hosted-only fields.
  retentionDescription:
    "How long a removed registry stays restorable, from 1 to 3650 days. After that its content is purged. Default 30.",
  retentionInvalid: "Enter a whole number of days from 1 to 3650.",
  strictNote:
    "New hosted registries start in strict mode: only names a reservation covers can be published. Reserve names after creating it, or turn strict mode off in Edit.",
  hostnameNote:
    "This ecosystem is served on its own hostname under the deployment's registry base domain. If none is configured, the server refuses it.",

  quota: (reason: string) => reason,
  summaryFallback: (reason: string) => reason,
} as const;

export const copyFor = (kind: RegistryKind): CreateCopy =>
  kind === "hosted" ? createMessages.hosted : createMessages.mirror;
