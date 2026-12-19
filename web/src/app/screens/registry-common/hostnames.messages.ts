import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import type { HostnameProblem } from "./hostnames-model";

// Copy for choosing and changing the hostnames of a Docker, Terraform or OCI Helm registry. A hostname is the address clients
// use (docker.example.com); the platform hostname is the one Kurra makes from the slug, which a registry keeps for life.
export function useHostnamesMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      // The create form.
      customLabel: t({
        id: "registry-common.hostnames.custom-label",
        message: "Custom hostname",
        comment:
          "Label of the optional field where a registry's own hostname, such as docker.example.com, is entered when the registry is created.",
      }),
      customPlaceholder: t({
        id: "registry-common.hostnames.custom-placeholder",
        message: "docker.example.com",
        comment:
          "Example shown inside the empty custom hostname field. Keep it a plausible hostname.",
      }),
      customDescriptionBase: (address: string) =>
        t({
          id: "registry-common.hostnames.custom-description-base",
          message: `Optional. Clients use ${address} instead of the platform hostname. This name is under the registry base domain, so nothing else needs setting up.`,
          comment:
            "Helper text of the custom hostname field when the typed name is under the registry base domain. The placeholder is the address clients will use.",
        }),
      customDescriptionOutside: (address: string) =>
        t({
          id: "registry-common.hostnames.custom-description-outside",
          message: `Optional. Clients use ${address} instead of the platform hostname. It must already resolve to Kurra and have a certificate: Kurra creates neither.`,
          comment:
            "Helper text of the custom hostname field when the typed name is on the organisation's own domain. The placeholder is the address clients will use. Kurra here is the product.",
        }),
      customDescriptionEmpty: t({
        id: "registry-common.hostnames.custom-description-empty",
        message:
          "Optional. A name such as docker.example.com that clients use instead of the platform hostname. You can add or change it later.",
        comment: "Helper text of the custom hostname field while it is empty.",
      }),
      slugOptional: t({
        id: "registry-common.hostnames.slug-optional",
        message:
          "Leave this empty to have it made from the custom hostname. It can't be changed later.",
        comment:
          "Extra helper text of the platform hostname field when a custom hostname has been entered, so the platform hostname may be left empty.",
      }),
      dnsTitle: t({
        id: "registry-common.hostnames.dns-title",
        message: "Add these DNS records first",
        comment:
          "Heading above the DNS records a person must create before Kurra accepts a hostname on their own domain.",
      }),
      dnsExplain: t({
        id: "registry-common.hostnames.dns-explain",
        message:
          "Kurra checks them when you save. The CNAME record shows where the name points, and the TXT record shows that your tenant is the one claiming it. Kurra checks the CNAME record again regularly, and releases the hostname if it stops pointing at this registry for long enough.",
        comment:
          "Explanation under the DNS records the person must create. CNAME and TXT are kinds of DNS record. Kurra is the product name.",
      }),
      dnsRecordLabel: t({
        id: "registry-common.hostnames.dns-record-label",
        message: "DNS records",
        comment:
          "Accessible label of the code block that shows the DNS records to create.",
      }),
      dnsNeedsSlug: t({
        id: "registry-common.hostnames.dns-needs-slug",
        message:
          "Enter the platform hostname above, or leave it empty to use the one made from this name.",
        comment:
          "Shown instead of the DNS records when the target of the CNAME record is not known yet.",
      }),
      problem: (p: Exclude<HostnameProblem, null>, baseDomain: string) => {
        switch (p) {
          case "required":
            return t({
              id: "registry-common.hostnames.problem-required",
              message: "Enter a hostname.",
              comment: "Validation error when a hostname field is empty.",
            });
          case "too-long":
            return t({
              id: "registry-common.hostnames.problem-too-long",
              message: "A hostname is at most 253 characters.",
              comment:
                "Validation error: the hostname is longer than DNS allows.",
            });
          case "one-label":
            return t({
              id: "registry-common.hostnames.problem-one-label",
              message: "Enter a full hostname, such as docker.example.com.",
              comment:
                "Validation error: the hostname has only one part, like docker.",
            });
          case "numeric-tld":
            return t({
              id: "registry-common.hostnames.problem-numeric-tld",
              message: "A hostname can't end in a number.",
              comment:
                "Validation error: the last part of the hostname is all digits, which makes it look like an IP address.",
            });
          case "base-domain":
            return t({
              id: "registry-common.hostnames.problem-base-domain",
              message: `${baseDomain} is the registry base domain itself. Add a name in front of it.`,
              comment:
                "Validation error. The placeholder is the registry base domain.",
            });
          case "nested":
            return t({
              id: "registry-common.hostnames.problem-nested",
              message: `Under ${baseDomain} a hostname is one name, with no dots in front of it.`,
              comment:
                "Validation error: the hostname has more than one part in front of the registry base domain. The placeholder is that domain.",
            });
          case "reserved":
            return t({
              id: "registry-common.hostnames.problem-reserved",
              message: "That name is kept for the platform. Choose another.",
              comment:
                "Validation error: the first part of the hostname is one Kurra keeps for itself, like www or api.",
            });
          case "invalid":
            return t({
              id: "registry-common.hostnames.problem-invalid",
              message:
                "Use lowercase letters, digits and hyphens in each part, with no hyphen at either end, no xn-- start and no hyphens in the third and fourth places.",
              comment:
                "Validation error: a part of the hostname breaks the rules for DNS names. xn-- is the prefix of internationalised names.",
            });
        }
      },

      // The edit form and the hostnames dialog.
      manage: t({
        id: "registry-common.hostnames.manage",
        message: "Manage hostnames",
        comment:
          "Button on a registry's edit form that opens the list of hostnames the registry is reached on.",
      }),
      hostnameHelp: t({
        id: "registry-common.hostnames.hostname-help",
        message:
          "The address Kurra tells clients to use. The registry's other hostnames keep working, so lockfiles that recorded them are still valid.",
        comment:
          "Helper text of the read-only hostname field in the edit form. Kurra is the product name.",
      }),
      drawerTitle: (name: string) =>
        t({
          id: "registry-common.hostnames.drawer-title",
          message: `Hostnames of ${name}`,
          comment:
            "Heading of the side panel that lists a registry's hostnames. The placeholder is the registry name.",
        }),
      drawerDescription: t({
        id: "registry-common.hostnames.drawer-description",
        message:
          "Every hostname below reaches this registry. Kurra tells clients to use the primary one; the others keep working until you release them.",
        comment:
          "Description in the side panel that lists a registry's hostnames. Kurra is the product name.",
      }),
      listLabel: t({
        id: "registry-common.hostnames.list-label",
        message: "Hostnames",
        comment: "Accessible label of the list of a registry's hostnames.",
      }),
      primary: t({
        id: "registry-common.hostnames.primary",
        message: "Primary",
        comment:
          "Badge on the hostname Kurra tells clients to use for a registry.",
      }),
      platform: t({
        id: "registry-common.hostnames.platform",
        message: "Platform",
        comment:
          "Badge on a registry's platform hostname, made from its slug, which is kept for life.",
      }),
      custom: t({
        id: "registry-common.hostnames.custom",
        message: "Custom",
        comment: "Badge on a hostname the person chose for a registry.",
      }),
      verified: t({
        id: "registry-common.hostnames.verified",
        message: "DNS verified",
        comment:
          "Status of a custom hostname whose DNS record was checked and points at the registry.",
      }),
      failing: (since: string) =>
        t({
          id: "registry-common.hostnames.failing",
          message: `DNS has not pointed at this registry since ${since}`,
          comment:
            "Status of a custom hostname whose DNS record stopped pointing at the registry. The placeholder is the date it started failing.",
        }),
      failingHelp: t({
        id: "registry-common.hostnames.failing-help",
        message:
          "Restore its CNAME record. Kurra releases a hostname that keeps failing, and the registry then falls back to its platform hostname.",
        comment:
          "Advice under a hostname whose DNS record stopped pointing at the registry. Kurra is the product name.",
      }),
      makePrimary: t({
        id: "registry-common.hostnames.make-primary",
        message: "Make primary",
        comment:
          "Button that makes one of a registry's hostnames the one Kurra tells clients to use.",
      }),
      release: t({
        id: "registry-common.hostnames.release",
        message: "Release",
        comment:
          "Button that releases a custom hostname so it stops serving the registry.",
      }),
      usage: (used: number, limit: number) =>
        t({
          id: "registry-common.hostnames.usage",
          message: `${used} of ${limit} custom hostnames used`,
          comment:
            "Usage line in the hostnames dialog. First number: custom hostnames the registry holds. Second: the most it may hold.",
        }),
      usageHelp: t({
        id: "registry-common.hostnames.usage-help",
        message:
          "The primary and any replaced hostname that still serves count. The platform hostname doesn't.",
        comment: "Explains what counts in the custom hostnames usage line.",
      }),
      limitReached: (limit: number) =>
        t({
          id: "registry-common.hostnames.limit-reached",
          message: plural(limit, {
            one: "This registry holds its limit of # custom hostname. Release one to add another, or ask for a higher limit.",
            other:
              "This registry holds its limit of # custom hostnames. Release one to add another, or ask for a higher limit.",
          }),
          comment:
            "Shown instead of the add-a-hostname form when the registry holds as many custom hostnames as it may. The number is the limit.",
        }),
      addTitle: t({
        id: "registry-common.hostnames.add-title",
        message: "Use another hostname",
        comment:
          "Heading of the part of the hostnames dialog where a new hostname is entered.",
      }),
      addLabel: t({
        id: "registry-common.hostnames.add-label",
        message: "New hostname",
        comment: "Label of the field where a new hostname is entered.",
      }),
      addHelp: t({
        id: "registry-common.hostnames.add-help",
        message:
          "It becomes the primary hostname. The current one keeps working until you release it.",
        comment: "Helper text of the new hostname field.",
      }),
      addSubmit: t({
        id: "registry-common.hostnames.add-submit",
        message: "Use this hostname",
        comment:
          "Button that starts making the entered hostname the registry's primary one.",
      }),
      close: t({
        id: "registry-common.hostnames.close",
        message: "Close",
        comment: "Button that closes the hostnames dialog.",
      }),

      // Confirming a change of the primary hostname.
      changeTitle: (host: string) =>
        t({
          id: "registry-common.hostnames.change-title",
          message: `Use ${host} as the hostname?`,
          comment:
            "Heading of the dialog that confirms a new primary hostname. The placeholder is the hostname.",
        }),
      changeConfirm: t({
        id: "registry-common.hostnames.change-confirm",
        message: "Change hostname",
        comment:
          "Confirm button of the dialog that changes the primary hostname.",
      }),
      changeConsequenceOld: (from: string) =>
        t({
          id: "registry-common.hostnames.change-consequence-old",
          message: `${from} keeps working until you release it, so existing clients are not cut off.`,
          comment:
            "Consequence line in the change hostname dialog. The placeholder is the hostname being replaced.",
        }),
      changeConsequenceRecords: t({
        id: "registry-common.hostnames.change-consequence-records",
        message:
          "Lockfiles and configuration that recorded the old name (image references, oci:// chart dependencies, .terraform.lock.hcl, module and provider sources) still point at it. Update them when you are ready to release it.",
        comment:
          "Consequence line in the change hostname dialog. The names are files and address formats, shown as written.",
      }),
      changeConsequenceLogin: t({
        id: "registry-common.hostnames.change-consequence-login",
        message:
          "Clients sign in per hostname, so docker login and terraform login have to be run again for the new name.",
        comment:
          "Consequence line in the change hostname dialog. docker login and terraform login are commands, shown as written.",
      }),
      changeClientImpact: (host: string) =>
        t({
          id: "registry-common.hostnames.change-client-impact",
          message: `Kurra tells clients to use ${host} from now on.`,
          comment:
            "Client impact line in the change hostname dialog. The placeholder is the new hostname. Kurra is the product name.",
        }),
      changed: (host: string) =>
        t({
          id: "registry-common.hostnames.changed",
          message: `${host} is now the hostname.`,
          comment:
            "Toast after the primary hostname was changed. The placeholder is the new hostname.",
        }),
      changeFailed: (host: string, reason: string) =>
        t({
          id: "registry-common.hostnames.change-failed",
          message: `Couldn't use ${host}. ${reason}`,
          comment:
            "Error in the change hostname dialog. The first placeholder is the hostname, the second why it failed and what to do.",
        }),

      // Releasing a hostname.
      releaseTitle: (host: string) =>
        t({
          id: "registry-common.hostnames.release-title",
          message: `Release ${host}?`,
          comment:
            "Heading of the dialog that releases a hostname. The placeholder is the hostname.",
        }),
      releaseEffect: t({
        id: "registry-common.hostnames.release-effect",
        message: "This hostname stops serving this registry at once.",
        comment: "Effect line in the release hostname dialog.",
      }),
      releaseConsequenceClients: t({
        id: "registry-common.hostnames.release-consequence-clients",
        message:
          "Clients still using it fail to connect, pull, push or sign in until they use another hostname.",
        comment: "Consequence line in the release hostname dialog.",
      }),
      releaseConsequenceUnder: (base: string) =>
        t({
          id: "registry-common.hostnames.release-consequence-under",
          message: `Names under ${base} stay reserved for this tenant: only it can take such a name again.`,
          comment:
            "Consequence line in the release hostname dialog for a name under the registry base domain. The placeholder is that domain.",
        }),
      releaseConsequenceOutside: t({
        id: "registry-common.hostnames.release-consequence-outside",
        message:
          "Anyone who can prove the name is theirs may then use it, including for another registry.",
        comment:
          "Consequence line in the release hostname dialog for a name on the organisation's own domain.",
      }),
      releaseConfirm: t({
        id: "registry-common.hostnames.release-confirm",
        message: "Release hostname",
        comment: "Confirm button of the release hostname dialog.",
      }),
      released: (host: string) =>
        t({
          id: "registry-common.hostnames.released",
          message: `${host} was released.`,
          comment:
            "Toast after a hostname was released. The placeholder is the hostname.",
        }),
      releaseFailed: (host: string, reason: string) =>
        t({
          id: "registry-common.hostnames.release-failed",
          message: `Couldn't release ${host}. ${reason}`,
          comment:
            "Error in the release hostname dialog. The first placeholder is the hostname, the second why it failed and what to do.",
        }),
    }),
    [t],
  );
}

export type HostnamesMessages = ReturnType<typeof useHostnamesMessages>;
