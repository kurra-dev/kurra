// Copy of the shared Add dialog, per kind.
import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import type { RegistryKind } from "../../lib/types-registries";
import {
  NAME_MAX,
  RETENTION_MAX,
  RETENTION_MIN,
  SLUG_MAX,
  URL_MAX,
  type FieldProblem,
} from "./registry-model";

export interface CreateCopy {
  title: string;
  description: string;
  submit: string;
  created: (name: string) => string;
  failed: (reason: string) => string;
  licenseReason: string;
}

export function useCreateMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      ecosystemLabel: t({
        id: "registry-common.create.ecosystem-label",
        message: "Ecosystem",
        comment:
          "Label of the field that picks the package ecosystem, such as npm or PyPI.",
      }),
      nameLabel: t({
        id: "registry-common.create.name-label",
        message: "Name",
        comment: "Label of the field for a registry's display name.",
      }),
      nameDescription: t({
        id: "registry-common.create.name-description",
        message: "Shown in lists. Leave it empty to use the slug.",
        comment:
          "Helper text of the name field. A slug is the short name in a registry's address.",
      }),
      nameTooLong: t({
        id: "registry-common.create.name-too-long",
        message: `Use ${{ max: format.number(NAME_MAX) }} characters or fewer.`,
        comment: "Validation error when the name is too long.",
      }),
      slugLabel: t({
        id: "registry-common.create.slug-label",
        message: "Slug",
        comment:
          "Label of the field for a registry's slug, the short name in its address.",
      }),
      slugDescription: (address: string) =>
        t({
          id: "registry-common.create.slug-description",
          message: `Clients use ${address}. You can't change the slug, and kurra never reuses it, even after you remove the registry.`,
          comment:
            "Helper text of the slug field. The placeholder is the address clients will use, with the slug filled in.",
        }),
      hostnameLabel: t({
        id: "registry-common.create.hostname-label",
        message: "Hostname",
        comment:
          "Label of the field for a registry's hostname, the first part of the address it is reached on. The rest of the address, the registry base domain, is shown beside the field.",
      }),
      hostnameDescription: (address: string) =>
        t({
          id: "registry-common.create.hostname-description",
          message: `Clients use ${address}. You can't change the hostname, and kurra never reuses it, even after you remove the registry.`,
          comment:
            "Helper text of the hostname field. The placeholder is the full address clients will use, with the hostname filled in.",
        }),
      /** The address clients will use for a path-addressed registry, with what has been typed so far. */
      pathAddress: (origin: string, ecosystem: string, slug: string) =>
        `${origin}/${ecosystem}/${
          slug ||
          t({
            id: "registry-common.create.slug-placeholder",
            message: "<slug>",
            comment:
              "Stand-in for a slug the person hasn't typed yet, inside an address. Keep the angle brackets.",
          })
        }/`,
      /** The address clients will use for a hostname-addressed registry, with what has been typed so far. */
      hostnameAddress: (scheme: string, slug: string, baseDomain: string) =>
        `${scheme}://${
          slug ||
          t({
            id: "registry-common.create.hostname-placeholder",
            message: "<hostname>",
            comment:
              "Stand-in for a hostname the person hasn't typed yet, inside an address. Keep the angle brackets.",
          })
        }.${
          baseDomain ||
          t({
            id: "registry-common.create.base-domain-placeholder",
            message: "<base domain>",
            comment:
              "Stand-in for the deployment's registry base domain inside an address, while it is not yet known. Keep the angle brackets.",
          })
        }`,
      slugTaken: t({
        id: "registry-common.create.slug-taken",
        message:
          "That slug is taken. A slug stays taken after its registry is removed, because kurra never reuses one.",
        comment: "Validation error when the slug is already in use.",
      }),
      slugProblem: (p: Exclude<FieldProblem, null>, hostname: boolean) => {
        switch (p) {
          case "required":
            return hostname
              ? t({
                  id: "registry-common.create.hostname-required",
                  message: "Enter a hostname.",
                  comment: "Validation error when the hostname field is empty.",
                })
              : t({
                  id: "registry-common.create.slug-required",
                  message: "Enter a slug.",
                  comment: "Validation error when the slug field is empty.",
                });
          case "too-long":
            return t({
              id: "registry-common.create.slug-too-long",
              message: `Use ${{ max: format.number(SLUG_MAX) }} characters or fewer.`,
              comment: "Validation error when the slug is too long.",
            });
          case "hyphen-edge":
            return hostname
              ? t({
                  id: "registry-common.create.hostname-hyphen-edge",
                  message: "A hostname can't start or end with a hyphen.",
                  comment: "Validation error for a hostname.",
                })
              : t({
                  id: "registry-common.create.slug-hyphen-edge",
                  message: "A slug can't start or end with a hyphen.",
                  comment: "Validation error for a slug.",
                });
          case "punycode":
            return t({
              id: "registry-common.create.hostname-punycode",
              message:
                "A hostname can't start with xn--, which marks an internationalized domain name.",
              comment:
                "Validation error for a hostname. xn-- is the prefix of internationalized domain names and is shown as typed.",
            });
          case "hyphen-pair":
            return t({
              id: "registry-common.create.hostname-hyphen-pair",
              message:
                "A hostname can't have hyphens in its third and fourth positions.",
              comment: "Validation error for a hostname.",
            });
          case "reserved":
            return t({
              id: "registry-common.create.hostname-reserved",
              message: "kurra reserves that hostname. Choose a different one.",
              comment:
                "Validation error when the hostname is kept for kurra itself.",
            });
          default:
            return hostname
              ? t({
                  id: "registry-common.create.hostname-invalid",
                  message:
                    "Use lowercase letters and digits, with hyphens between them. A hostname is one DNS label, so it can't contain a dot.",
                  comment:
                    "Validation error for a hostname, which becomes the first part of the registry's address.",
                })
              : t({
                  id: "registry-common.create.slug-invalid-path",
                  message: "Use lowercase letters, digits and hyphens only.",
                  comment: "Validation error for a slug.",
                });
        }
      },
      retentionLabel: t({
        id: "registry-common.create.retention-label",
        message: "Retention",
        comment:
          "Label of the field for how many days a removed registry is kept before it is purged.",
      }),
      retentionUnit: t({
        id: "registry-common.create.retention-unit",
        message: "days",
        comment: "Unit shown inside the retention field. Lowercase, plural.",
      }),
      retentionDescription: t({
        id: "registry-common.create.retention-description",
        message: `Days a removed registry stays restorable, from ${{ min: format.number(RETENTION_MIN) }} to ${{ max: format.number(RETENTION_MAX) }}. After that, kurra purges its content. The default is ${{ days: format.number(30) }}.`,
        comment: "Helper text of the retention field in the Add dialog.",
      }),
      retentionInvalid: t({
        id: "registry-common.create.retention-invalid",
        message: `Enter a whole number of days from ${{ min: format.number(RETENTION_MIN) }} to ${{ max: format.number(RETENTION_MAX) }}.`,
        comment: "Validation error for the retention field.",
      }),

      mirror: {
        title: t({
          id: "registry-common.create.mirror-title",
          message: "Add mirror",
          comment: "Heading of the dialog that adds a mirror.",
        }),
        description: t({
          id: "registry-common.create.mirror-description",
          message:
            "A mirror fetches packages from an upstream the first time something asks for them, and keeps a copy. Choose the ecosystem, name the mirror and enter the upstream URL.",
          comment:
            "Description of the Add mirror dialog. The upstream is the external registry the mirror fetches from.",
        }),
        submit: t({
          id: "registry-common.create.mirror-submit",
          message: "Add mirror",
          comment: "Button that adds a mirror.",
        }),
        created: (name: string) =>
          t({
            id: "registry-common.create.mirror-created",
            message: `Added mirror ${name}`,
            comment:
              "Notification after a mirror is added. The placeholder is the mirror name.",
          }),
        failed: (reason: string) =>
          t({
            id: "registry-common.create.mirror-failed",
            message: `Couldn't add the mirror. ${reason}`,
            comment:
              "Error in the Add mirror dialog. The placeholder is a sentence that says why and what to do.",
          }),
        licenseReason: "",
      } satisfies CreateCopy,
      hosted: {
        title: t({
          id: "registry-common.create.hosted-title",
          message: "Create hosted registry",
          comment: "Heading of the dialog that creates a hosted registry.",
        }),
        description: t({
          id: "registry-common.create.hosted-description",
          message:
            "kurra stores and serves the packages your teams publish to it, in this tenant's storage bucket. Choose the ecosystem and a slug.",
          comment:
            "Description of the Create hosted registry dialog. A tenant is a team or business unit with its own registries.",
        }),
        submit: t({
          id: "registry-common.create.hosted-submit",
          message: "Create registry",
          comment: "Button that creates a hosted registry.",
        }),
        created: (name: string) =>
          t({
            id: "registry-common.create.hosted-created",
            message: `Created hosted registry ${name}`,
            comment:
              "Notification after a hosted registry is created. The placeholder is the registry name.",
          }),
        failed: (reason: string) =>
          t({
            id: "registry-common.create.hosted-failed",
            message: `Couldn't create the hosted registry. ${reason}`,
            comment:
              "Error in the Create hosted registry dialog. The placeholder is a sentence that says why and what to do.",
          }),
        licenseReason: t({
          id: "registry-common.create.hosted-license-reason",
          message:
            "Creating a hosted registry requires the Enterprise plan. Ask an organization owner about your plan.",
          comment:
            "Shown in the Create hosted registry dialog when the plan has no hosted registries.",
        }),
      } satisfies CreateCopy,

      // Mirror-only fields.
      upstreamUrlLabel: t({
        id: "registry-common.create.upstream-url-label",
        message: "Upstream URL",
        comment:
          "Label of the field for the address of the external registry a mirror fetches from.",
      }),
      upstreamUrlDescription: t({
        id: "registry-common.create.upstream-url-description",
        message:
          "The registry this mirror fetches from, for example https://registry.npmjs.org. It must be reachable on a public address.",
        comment: "Helper text of the upstream URL field in the Add dialog.",
      }),
      upstreamUrlRequired: t({
        id: "registry-common.create.upstream-url-required",
        message: "Enter the upstream URL.",
        comment: "Validation error when the upstream URL field is empty.",
      }),
      upstreamUrlInvalid: t({
        id: "registry-common.create.upstream-url-invalid",
        message: "Enter an http or https URL without a username or password.",
        comment: "Validation error for the upstream URL field.",
      }),
      upstreamUrlTooLong: t({
        id: "registry-common.create.upstream-url-too-long",
        message: `Use ${{ max: format.number(URL_MAX) }} characters or fewer.`,
        comment: "Validation error when the upstream URL is too long.",
      }),
      privateNetwork: t({
        id: "registry-common.create.private-network",
        message:
          "kurra can only reach public addresses. Loopback, link-local and private networks are blocked unless they're on the network allowlist, and the host must resolve.",
        comment:
          "Validation error for the upstream URL. The network allowlist is the organization's list of approved private network ranges that mirrors may reach.",
      }),
      privateNetworkLink: t({
        id: "registry-common.create.private-network-link",
        message: "Manage the network allowlist",
        comment:
          "Link to the organization settings where the network allowlist is edited.",
      }),
      privateNetworkPlain: t({
        id: "registry-common.create.private-network-plain",
        message:
          "An organization admin can add the range to the network allowlist, which requires the Enterprise plan.",
        comment:
          "Shown with the private network error when the person can't edit the network allowlist.",
      }),
      credentialLabel: t({
        id: "registry-common.create.credential-label",
        message: "Upstream credential",
        comment:
          "Label of the field that picks the stored secret a mirror uses to authenticate to its upstream.",
      }),
      credentialNone: t({
        id: "registry-common.create.credential-none",
        message: "None (anonymous)",
        comment:
          "Option that means the mirror fetches from its upstream without authenticating.",
      }),
      credentialDescription: t({
        id: "registry-common.create.credential-description",
        message: "How kurra authenticates to the upstream.",
        comment:
          "Helper text of the upstream credential field in the Add dialog.",
      }),
      credentialsLink: t({
        id: "registry-common.create.credentials-link",
        message: "Manage upstream credentials",
        comment: "Link to the page where upstream credentials are managed.",
      }),
      credentialGone: t({
        id: "registry-common.create.credential-gone",
        message:
          "That upstream credential doesn't exist in this tenant. Choose another.",
        comment:
          "Validation error when the chosen upstream credential is gone.",
      }),
      credentialNotBound: t({
        id: "registry-common.create.credential-not-bound",
        message:
          "That upstream credential isn't allowed to be sent to this upstream URL. Add the URL to its allowed upstreams, or choose another credential.",
        comment:
          "Validation error when the chosen upstream credential's allowed upstreams don't cover the mirror's upstream URL.",
      }),

      // Hosted-only notes.
      strictLabel: t({
        id: "registry-common.create.strict-label",
        message: "Strict mode",
        comment:
          "Label of the switch for a new hosted registry's strict mode, on by default.",
      }),
      strictHelp: t({
        id: "registry-common.create.strict-help",
        message:
          "On, the registry accepts only packages whose names are reserved in it; reserve names after you create it. Off, it accepts any name except one that a mirror in this tenant already serves.",
        comment: "Helper text of the strict mode switch in the Create form.",
      }),
      hostnameNote: t({
        id: "registry-common.create.hostname-note",
        message:
          "Registries for this ecosystem are reached on their own hostname under the registry base domain.",
        comment:
          "Helper text shown when the chosen ecosystem is addressed by hostname instead of a path.",
      }),
      noBaseDomain: t({
        id: "registry-common.create.no-base-domain",
        message:
          "This deployment has no registry base domain, so it can't host registries for this ecosystem. An operator sets one with KURRA_REGISTRY_BASE_DOMAIN.",
        comment:
          "Warning under the ecosystem field when the chosen ecosystem needs its own hostname and the deployment has no registry base domain. KURRA_REGISTRY_BASE_DOMAIN is an environment variable, shown as written.",
      }),
      noBaseDomainReason: t({
        id: "registry-common.create.no-base-domain-reason",
        message: "This deployment has no registry base domain.",
        comment:
          "Reason shown beside the disabled create button when the chosen ecosystem needs its own hostname and the deployment has no registry base domain.",
      }),
      noBaseDomainOption: (ecosystem: string) =>
        t({
          id: "registry-common.create.no-base-domain-option",
          message: `${ecosystem} (needs a registry base domain)`,
          comment:
            "An ecosystem in the list that is disabled because the deployment has no registry base domain. The placeholder is the ecosystem's name.",
        }),
    }),
    [t, format],
  );
}

export type CreateMessages = ReturnType<typeof useCreateMessages>;

export const copyFor = (m: CreateMessages, kind: RegistryKind): CreateCopy =>
  kind === "hosted" ? m.hosted : m.mirror;
