import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import {
  ECOSYSTEM_NAMES,
  type Ecosystem,
} from "@/components/ecosystem-tile/ecosystem-tile.registry";
import { listFormat } from "@/lib/i18n";

import {
  coveredBy,
  notCoveredBy,
  type ControlId,
  type CoverageCause,
  type CoverageLevel,
  type CoverageNeed,
} from "../../lib/control-coverage";
import { NO_FLOOR } from "./policy-model";

export type PoliciesMessages = ReturnType<typeof usePoliciesMessages>;

const and = listFormat({ style: "long", type: "conjunction" });

// The server calls Docker's ecosystem "docker"; the registry of names calls it "oci".
const ecosystemName = (eco: string) =>
  ECOSYSTEM_NAMES[(eco === "docker" ? "oci" : eco) as Ecosystem] ?? eco;

/** "npm, PyPI and Cargo": the ecosystems a control covers, or does not, from the server's coverage table. */
const namesCovered = (control: ControlId) =>
  and.format(coveredBy(control).map(ecosystemName));
const namesNotCovered = (control: ControlId) =>
  and.format(notCoveredBy(control).map(ecosystemName));

/** All copy for the Policies page, in the active locale. */
export function usePoliciesMessages() {
  const { t } = useLingui();
  return useMemo(() => {
    const daysText = (days: number) =>
      t({
        id: "policies.min-age-days-value",
        message: plural(days, { one: "# day", other: "# days" }),
        comment: "Value of a minimum age. # is a number of days.",
      });
    return {
      pageTitle: t({
        id: "policies.page-title",
        message: "Policies",
        comment:
          "Heading of the page where a tenant or organization sets its advisory severity thresholds and which ecosystems can be used. Matches the navigation item.",
      }),
      documentTitle: t({
        id: "policies.document-title",
        message: "Policies | Kurra",
        comment: "Browser tab title. Kurra is the product name.",
      }),
      routeKey: "compliance/policies",
      description: t({
        id: "policies.description",
        message:
          "Set which advisories block a package, how long a version must have been published before it can be used, and which ecosystems this tenant can use. Advisory blocking covers npm through its own advisory feed and every other ecosystem through OSV.dev.",
        comment:
          "Page description under the heading. Ecosystem names are product names and stay as written.",
      }),

      orgDocumentTitle: t({
        id: "policies.org-document-title",
        message: "Organization policies | Kurra",
        comment:
          "Browser tab title of the organization's Policies page. Kurra is the product name.",
      }),
      orgRouteKey: "organization/policies",
      orgDescription: t({
        id: "policies.org-description",
        message:
          "Set the minimums every tenant in the organization inherits: which advisories block a package, how long a version must have been published, how strictly signatures and attestations are checked, and which ecosystems can be used. A tenant can tighten these but never loosen them.",
        comment:
          "Description under the heading of the organization's Policies page.",
      }),
      orgNoPermissionTitle: t({
        id: "policies.org-no-permission-title",
        message: "You need access to view organization policies",
        comment:
          "Title shown to someone who lacks the permissions to see the organization's policies.",
      }),
      orgNoPermissionDescription: t({
        id: "policies.org-no-permission-description",
        message:
          "Organization policies need the `org_settings:read` and `org_tenants:read` permissions, which every organization role includes. An organization owner can grant one. This tenant's policies are under Compliance.",
        comment:
          "Body shown to someone who lacks the permissions to see the organization's policies. The permission keys stay as written. Compliance is the name of a menu section.",
      }),

      formTitle: t({
        id: "policies.form-title",
        message: "Advisory checks, release age and ecosystem access",
        comment: "Heading of the settings form.",
      }),
      tenantChip: (name: string) =>
        t({
          id: "policies.tenant-chip",
          message: `Tenant ${{ name }}`,
          comment:
            "Chip that says whose settings the form edits. The placeholder is a tenant name.",
        }),
      organizationChip: (name: string) =>
        t({
          id: "policies.organization-chip",
          message: `Organization ${{ name }}`,
          comment:
            "Chip that says whose settings the form edits. The placeholder is an organization name.",
        }),
      scopeBaseline: (patterns: string) =>
        t({
          id: "policies.scope-baseline",
          message: `Organization requires attestations for: ${{ patterns }}`,
          comment:
            "Line under the tenant's list of packages that must have an attestation. The organization's patterns always apply; the tenant can add more. The placeholder is a list of patterns, or None.",
        }),
      publishersBaseline: (patterns: string) =>
        t({
          id: "policies.publishers-baseline",
          message: `Organization allows: ${{ patterns }}`,
          comment:
            "Line under the tenant's list of allowed publishers. A tenant list can only narrow the organization's. The placeholder is a list of patterns, or the text used when any publisher is accepted.",
        }),
      ecosystemBaseline: (value: string) =>
        t({
          id: "policies.ecosystem-baseline",
          message: `Organization: ${{ value }}`,
          comment:
            "Line under a tenant's ecosystem switch. The placeholder is Allowed or Off.",
        }),

      groupEcosystems: t({
        id: "policies.group-ecosystems",
        message: "Ecosystem access",
        comment:
          "Heading of the group of switches that allow or turn off each ecosystem.",
      }),
      groupMinAge: t({
        id: "policies.group-new-and-lookalike",
        message: "New and lookalike packages",
        comment:
          "Heading of the group of settings for packages whose names imitate popular ones and for versions published too recently.",
      }),
      minAgeDaysLabel: t({
        id: "policies.min-age-days-label",
        message: "Minimum age",
        comment:
          "Label of the number of days a version must have been published before it can be used.",
      }),
      minAgeDaysHelp: t({
        id: "policies.min-age-days-help",
        message:
          "Versions newer than this can't be downloaded. npm and PyPI tools skip them and pick an older version. Other clients still see them, and downloading one fails. Unless your organization sets one, the default is 7 days. Enter 0 for no minimum.",
        comment: "Help text under the minimum age in days, at tenant level.",
      }),
      minAgeDaysOrgHelp: t({
        id: "policies.min-age-days-org-help",
        message:
          "Versions newer than this can't be downloaded. npm and PyPI tools skip them and pick an older version. Other clients still see them, and downloading one fails. A tenant can wait longer but not less. Left empty, each tenant gets the default of 7 days and can change it. Enter 0 for no minimum.",
        comment:
          "Help text under the minimum age in days, at organization level.",
      }),
      minAgeCoverage: t({
        id: "policies.min-age-coverage",
        message: `Not covered: ${{ names: namesNotCovered("minimum_age") }}. Their registries don't give a publish time Kurra can trust.`,
        comment:
          "Added to the help text of the minimum age. The placeholder is a list of ecosystem names, such as Docker, Helm and Terraform, or a single name; the names are product names and stay as written.",
      }),
      minAgeDaysValue: (days: number) =>
        days > 0
          ? daysText(days)
          : t({
              id: "policies.min-age-none",
              message: "No minimum",
              comment:
                "Value of a minimum age of 0 days, so new versions are not held back.",
            }),
      minAgeDaysNotSet: t({
        id: "policies.min-age-days-not-set",
        message: "Not set (7 days)",
        comment:
          "Value of an organization's minimum age that isn't set, so each tenant gets the default of 7 days.",
      }),
      reputationLabel: t({
        id: "policies.reputation-label",
        message: "Lookalike names",
        comment:
          "Label of the setting that decides what happens to a package whose name imitates a popular package's.",
      }),
      reputationHelp: t({
        id: "policies.reputation-help",
        message:
          "A package whose name imitates a popular package's, such as reqests for requests. Warn serves it with a warning header; Block refuses it. The default is Warn.",
        comment:
          "Help text under the lookalike names setting, at tenant level. reqests and requests are package names and stay as written.",
      }),
      reputationOrgHelp: t({
        id: "policies.reputation-org-help",
        message:
          "A package whose name imitates a popular package's, such as reqests for requests. Warn serves it with a warning header; Block refuses it, and no tenant can change that. Not set leaves each tenant on Warn, the default, to choose.",
        comment:
          "Help text under the lookalike names setting, at organization level. reqests and requests are package names and stay as written.",
      }),
      reputationValue: (value: string) => {
        switch (value) {
          case "warn":
            return t({
              id: "policies.reputation-warn",
              message: "Warn",
              comment:
                "Option that serves a lookalike package with a warning header.",
            });
          case "block":
            return t({
              id: "policies.reputation-block",
              message: "Block",
              comment: "Option that refuses a lookalike package.",
            });
          default:
            return t({
              id: "policies.reputation-not-set",
              message: "Not set",
              comment:
                "Option for an organization that sets no value, so each tenant chooses and the default, Warn, applies.",
            });
        }
      },
      minAgeDaysUnit: t({
        id: "policies.min-age-days-unit",
        message: "days",
        comment: "Unit shown next to a number of days.",
      }),
      minAgeOverridesLabel: t({
        id: "policies.min-age-overrides-label",
        message: "Longer wait per ecosystem",
        comment:
          "Label of the list that sets a longer minimum age for single ecosystems.",
      }),
      minAgeOverridesHelp: t({
        id: "policies.min-age-overrides-help",
        message:
          "Sets a longer wait for one ecosystem. An ecosystem uses the larger of its own days and the minimum age.",
        comment: "Help text under the per-ecosystem minimum age list.",
      }),
      uncoveredOverridesNote: (ecosystems: readonly string[]) =>
        t({
          id: "policies.uncovered-overrides-note",
          message: `There's also a value here for ${{ names: and.format(ecosystems.map(ecosystemName)) }}, which this policy doesn't apply to. Saving a change to this list removes it.`,
          comment:
            "Added to the help text of a per-ecosystem list that holds an entry for an ecosystem the policy does not apply to. The placeholder is a list of ecosystem names; the names are product names and stay as written.",
        }),
      minAgeOverridesNone: t({
        id: "policies.min-age-overrides-none",
        message: "None",
        comment: "Value of the per-ecosystem list when no ecosystem is in it.",
      }),
      minAgeOverrideEntry: (eco: string, days: number) => {
        const wait = daysText(days);
        return t({
          id: "policies.min-age-override-entry",
          message: `${{ eco }}: ${{ wait }}`,
          comment:
            "One entry of the per-ecosystem list. The first placeholder is an ecosystem name, the second a number of days such as 14 days.",
        });
      },
      minAgeOverrideDaysLabel: (eco: string) =>
        t({
          id: "policies.min-age-override-days-label",
          message: `Days for ${{ eco }}`,
          comment:
            "Accessible name of the number field for one ecosystem's minimum age. The placeholder is an ecosystem name.",
        }),
      minAgeOverrideRemove: (eco: string) =>
        t({
          id: "policies.min-age-override-remove",
          message: `Remove ${{ eco }}`,
          comment:
            "Accessible name of the button that takes an ecosystem out of the per-ecosystem list. The placeholder is an ecosystem name.",
        }),
      minAgeOverrideRemoveBlocked: t({
        id: "policies.min-age-override-remove-blocked",
        message:
          "The organization sets a wait for this ecosystem. A tenant can't remove it.",
        comment:
          "Why an ecosystem can't be taken out of the per-ecosystem list.",
      }),
      minAgeOverrideAddLabel: t({
        id: "policies.min-age-override-add-label",
        message: "Add an ecosystem",
        comment:
          "Accessible name and placeholder of the menu that adds an ecosystem to the per-ecosystem list.",
      }),
      minAgeUnknownLabel: t({
        id: "policies.min-age-unknown-label",
        message: "Unknown age",
        comment:
          "Label of the setting for versions whose upstream gives no publish time.",
      }),
      minAgeUnknownHelp: t({
        id: "policies.min-age-unknown-help",
        message:
          "What Kurra does with a version whose upstream gives no publish time. Go and Composer report a time that the publisher sets, which can be backdated.",
        comment:
          "Help text under the unknown age setting. Go and Composer are product names.",
      }),
      minAgeActionLabel: (value: string) => {
        switch (value) {
          case "block":
            return t({
              id: "policies.min-age-action-block",
              message: "Block",
              comment: "Option that refuses a version when its age is unknown.",
            });
          case "allow":
            return t({
              id: "policies.min-age-action-allow",
              message: "Allow",
              comment:
                "Option that lets a version through when its age is unknown.",
            });
          default:
            return t({
              id: "policies.min-age-not-set",
              message: "Not set",
              comment:
                "Option for an organization that sets no value, so each tenant chooses and the default applies.",
            });
        }
      },
      minAgeBypassLabel: t({
        id: "policies.min-age-bypass-label",
        message: "Security fix bypass",
        comment:
          "Label of the setting that lets a version that fixes a known advisory skip the age check.",
      }),
      minAgeBypassHelp: t({
        id: "policies.min-age-bypass-help",
        message:
          "When automatic, the default, a version that an advisory names as its fix skips the age check. This covers Cargo, Go, Maven, NuGet and PyPI, where Kurra holds advisory data from OSV, and nothing else.",
        comment:
          "Help text under the security fix bypass setting. OSV is a public vulnerability database; the ecosystem names are product names.",
      }),
      minAgeBypassValue: (value: string) => {
        switch (value) {
          case "off":
            return t({
              id: "policies.min-age-bypass-off",
              message: "Off",
              comment: "Option that never skips the age check.",
            });
          case "auto":
            return t({
              id: "policies.min-age-bypass-auto",
              message: "Automatic",
              comment:
                "Option that skips the age check for a version that fixes a known advisory.",
            });
          default:
            return t({
              id: "policies.min-age-bypass-not-set",
              message: "Not set",
              comment:
                "Option for an organization that sets no value, so each tenant chooses and the default applies.",
            });
        }
      },
      minAgeBelowFloor: (eco: string | null, floor: number) => {
        const wait = daysText(floor);
        return eco === null
          ? t({
              id: "policies.min-age-below-floor",
              message: `The minimum age can't be less than the organization's ${{ wait }}.`,
              comment:
                "Error when a tenant's minimum age is below the organization's. The placeholder is a number of days such as 7 days.",
            })
          : t({
              id: "policies.min-age-eco-below-floor",
              message: `The ${{ eco }} minimum age can't be less than the organization's ${{ wait }}.`,
              comment:
                "Error when a tenant's minimum age for one ecosystem is below the organization's. The first placeholder is an ecosystem name, the second a number of days such as 30 days.",
            });
      },
      groupVerification: t({
        id: "policies.group-verification",
        message: "Upstream verification",
        comment:
          "Heading of the group of settings for what to do with a version whose signature or checksum from its upstream registry is missing, does not match, or could not be checked.",
      }),
      groupAttestation: t({
        id: "policies.group-attestation",
        message: "Build attestation",
        comment:
          "Heading of the group of settings for the signed statement, published with a version, of which project and workflow built it.",
      }),
      modeLabel: (mode: string) => {
        switch (mode) {
          case "warn":
            return t({
              id: "policies.mode-warn",
              message: "Warn",
              comment:
                "Option of a policy: let the version through and write a warning in the log.",
            });
          case "require":
            return t({
              id: "policies.mode-require",
              message: "Require",
              comment:
                "Option of a policy: refuse the version when the check fails.",
            });
          default:
            return t({
              id: "policies.mode-off",
              message: "Off",
              comment:
                "Option of a policy: the result is recorded and shown, and nothing is refused.",
            });
        }
      },
      modeBelowMinimum: t({
        id: "policies.mode-below-minimum",
        message: "Less strict than the organization's policy.",
        comment:
          "Why a policy option can't be chosen: it is less strict than the organization's.",
      }),
      modeBelowFloor: (eco: string | null, mode: string) =>
        eco === null
          ? t({
              id: "policies.mode-below-floor",
              message: `The policy can't be less strict than the organization's ${{ mode }}.`,
              comment:
                "Error when a tenant's policy is less strict than the organization's. The placeholder is a policy option such as Warn or Require.",
            })
          : t({
              id: "policies.mode-eco-below-floor",
              message: `The ${{ eco }} policy can't be less strict than the organization's ${{ mode }}.`,
              comment:
                "Error when a tenant's policy for one ecosystem is less strict than the organization's. The first placeholder is an ecosystem name, the second a policy option such as Warn or Require.",
            }),
      verificationModeLabel: t({
        id: "policies.verification-mode-label",
        message: "Verification policy",
        comment:
          "Label of the setting that chooses what happens to a version whose upstream verification fails.",
      }),
      verificationModeHelp: t({
        id: "policies.verification-mode-help",
        message:
          "What Kurra does with a version whose signature or checksum from its upstream is missing, doesn't match, or can't be checked. Off records the result and shows it. Warn lets the version through with a warning in the log. Require blocks it.",
        comment: "Help text under the upstream verification policy.",
      }),
      verificationOverridesLabel: t({
        id: "policies.verification-overrides-label",
        message: "Stricter for an ecosystem",
        comment:
          "Label of the list that sets a stricter upstream verification policy for single ecosystems.",
      }),
      verificationOverridesHelp: t({
        id: "policies.verification-overrides-help",
        message: `An ecosystem uses the stricter of its own policy and the policy above. A mirror of apt, RPM, Alpine (apk), Maven or a Helm repository also needs its signing keys registered, or its files can't be verified. This policy does nothing for ${{ names: namesNotCovered("registry_signature") }}.`,
        comment:
          "Help text under the per-ecosystem upstream verification list. The placeholder is a list of ecosystem names where the policy has no effect; the names are product names and stay as written.",
      }),
      attestationModeLabel: t({
        id: "policies.attestation-mode-label",
        message: "Attestation policy",
        comment:
          "Label of the setting that chooses what happens to a version whose build attestation is not accepted.",
      }),
      attestationModeHelp: t({
        id: "policies.attestation-mode-help",
        message:
          "What happens to a version whose build attestation isn't accepted. Off: the result is shown, nothing else. Warn: the version is allowed, with a warning in the log. Require: the version is blocked. Under Require, only the packages listed below must have an attestation, but an attestation that doesn't verify or comes from a publisher that isn't allowed is always blocked.",
        comment: "Help text under the build attestation policy.",
      }),
      attestationOverridesLabel: t({
        id: "policies.attestation-overrides-label",
        message: "Stricter for an ecosystem",
        comment:
          "Label of the list that sets a stricter build attestation policy for single ecosystems.",
      }),
      attestationOverridesHelp: t({
        id: "policies.attestation-overrides-help",
        message: `An ecosystem uses the stricter of its own policy and the policy above. Only ${{ names: namesCovered("build_attestation") }} publish build attestations, and only on their public registries.`,
        comment:
          "Help text under the per-ecosystem build attestation list. The placeholder is a list of ecosystem names; the names are product names and stay as written.",
      }),
      verificationOverrideEntry: (eco: string, mode: string) =>
        t({
          id: "policies.verification-override-entry",
          message: `${{ eco }}: ${{ mode }}`,
          comment:
            "One entry of the per-ecosystem policy list. The first placeholder is an ecosystem name, the second a policy option such as Warn or Require.",
        }),
      verificationOverrideModeLabel: (eco: string) =>
        t({
          id: "policies.verification-override-mode-label",
          message: `Policy for ${{ eco }}`,
          comment:
            "Accessible name of the choice of policy for one ecosystem. The placeholder is an ecosystem name.",
        }),
      verificationOverrideRemove: (eco: string) =>
        t({
          id: "policies.verification-override-remove",
          message: `Remove ${{ eco }}`,
          comment:
            "Accessible name of the button that takes an ecosystem out of the per-ecosystem policy list. The placeholder is an ecosystem name.",
        }),
      verificationOverrideRemoveBlocked: t({
        id: "policies.verification-override-remove-blocked",
        message:
          "The organization sets a policy for this ecosystem. A tenant can't remove it.",
        comment:
          "Why an ecosystem can't be taken out of the per-ecosystem policy list.",
      }),
      verificationOverridesNone: t({
        id: "policies.verification-overrides-none",
        message: "None",
        comment:
          "Value of the per-ecosystem policy list when no ecosystem is in it.",
      }),
      attestationScopeLabel: t({
        id: "policies.attestation-scope-label",
        message: "Packages that need an attestation",
        comment:
          "Label of the list of package name patterns whose versions must have a verified build attestation.",
      }),
      attestationScopeHelp: t({
        id: "policies.attestation-scope-help",
        message:
          "Package names, for example @myorg/* or lodash. * matches any run of characters. Under Require, a package on this list must have a verified attestation; other packages may have none. Without a list, no package is required to have one.",
        comment:
          "Help text under the list of packages that need a build attestation. The examples are package names and stay as written.",
      }),
      attestationScopeOrgHelp: t({
        id: "policies.attestation-scope-org-help",
        message:
          "Package names, for example @myorg/* or lodash. * matches any run of characters. Tenants add their own on top of these. Under Require, a package on the list must have a verified attestation; other packages may have none.",
        comment:
          "Help text under the list of packages that need a build attestation, at organization level. The examples are package names and stay as written.",
      }),
      attestationPublishersLabel: t({
        id: "policies.attestation-publishers-label",
        message: "Allowed publishers",
        comment:
          "Label of the list of patterns for who may have built a package, matched against the workflow that did.",
      }),
      attestationPublishersHelp: t({
        id: "policies.attestation-publishers-help",
        message:
          "Patterns matched against the workflow that built the package, for example https://github.com/myorg/*. Leave it empty to accept any publisher whose attestation verifies. When the organization sets a list too, a publisher must match both.",
        comment:
          "Help text under the list of allowed publishers. The example is a web address and stays as written.",
      }),
      attestationPublishersOrgHelp: t({
        id: "policies.attestation-publishers-org-help",
        message:
          "Patterns matched against the workflow that built the package, for example https://github.com/myorg/*. Leave it empty to accept any publisher whose attestation verifies. A tenant can narrow this list with its own, never widen it.",
        comment:
          "Help text under the list of allowed publishers, at organization level. The example is a web address and stays as written.",
      }),
      attestationPublishersNone: t({
        id: "policies.attestation-publishers-none",
        message: "Any publisher",
        comment:
          "Value of the list of allowed publishers when it is empty: every publisher whose attestation verifies is accepted.",
      }),
      patternsNone: t({
        id: "policies.patterns-none",
        message: "None",
        comment: "Value of a list of patterns when it is empty.",
      }),
      patternFieldLabel: t({
        id: "policies.pattern-field-label",
        message: "New pattern",
        comment: "Accessible name of the field where a pattern is typed.",
      }),
      patternPlaceholder: t({
        id: "policies.pattern-placeholder",
        message: "Add a pattern",
        comment: "Placeholder of the field where a pattern is typed.",
      }),
      patternAdd: t({
        id: "policies.pattern-add",
        message: "Add",
        comment: "Button that adds the typed pattern to the list.",
      }),
      patternRemove: (pattern: string) =>
        t({
          id: "policies.pattern-remove",
          message: `Remove ${{ pattern }}`,
          comment:
            "Accessible name of the button that takes a pattern out of the list. The placeholder is the pattern.",
        }),
      patternRemoveBlocked: t({
        id: "policies.pattern-remove-blocked",
        message:
          "The organization sets this pattern. A tenant can't remove it.",
        comment: "Why a pattern can't be taken out of a list.",
      }),
      patternTooLong: t({
        id: "policies.pattern-too-long",
        message: "A pattern can have at most 256 characters.",
        comment: "Error when a pattern is longer than the limit.",
      }),
      patternListTooLong: t({
        id: "policies.pattern-list-too-long",
        message: "A list can have at most 200 patterns.",
        comment: "Error when a list of patterns is longer than the limit.",
      }),
      patternDuplicate: t({
        id: "policies.pattern-duplicate",
        message: "That pattern is already in the list.",
        comment: "Error when a pattern typed is already in the list.",
      }),
      verificationLockedTitle: t({
        id: "policies.verification-locked-title",
        message: "Upstream verification policies aren't in your plan",
        comment:
          "Heading of the locked state that replaces the upstream verification and build attestation settings.",
      }),
      verificationLockedDescription: t({
        id: "policies.verification-locked-description",
        message:
          "Without them, Kurra still checks and shows what each upstream publishes, but doesn't warn or block. The other policies still apply.",
        comment:
          "Body of the locked state for the upstream verification and build attestation policies.",
      }),
      verificationFeature: t({
        id: "policies.verification-feature",
        message: "Upstream verification policies",
        comment:
          "Name of the locked feature, followed by the plan that includes it.",
      }),
      groupAdvisories: t({
        id: "policies.group-advisories",
        message: "Security advisories",
        comment:
          "Heading of the group of settings that block packages with known advisories. The settings apply to every advisory source.",
      }),
      enabledLabel: t({
        id: "policies.enabled-label",
        message: "Block on advisories",
        comment: "Label of the switch that turns advisory blocking on or off.",
      }),
      enabledHelp: t({
        id: "policies.enabled-help",
        message:
          "Blocks versions that have an advisory at or above the threshold. Applies to every advisory source: npm advisories and OSV data. When off, Kurra doesn't block on advisories.",
        comment:
          "Help text under the advisory blocking switch. npm and OSV are product names.",
      }),
      blockLabel: t({
        id: "policies.block-label",
        message: "Block at or above severity",
        comment:
          "Label of the severity threshold from which versions are blocked.",
      }),
      blockHelp: t({
        id: "policies.block-help",
        message:
          "A version with an advisory at this severity or higher is blocked, and clients can't install it. Applies only while advisory blocking is on.",
        comment: "Help text under the block threshold.",
      }),
      floorBlockLabel: t({
        id: "policies.floor-block-label",
        message: "Minimum block threshold",
        comment: "Label of the organization's lowest allowed block threshold.",
      }),
      lockedReason: t({
        id: "policies.locked-reason",
        message: "The organization sets this value. A tenant can't change it.",
        comment: "Why a value can't be edited at all.",
      }),
      floorHelp: t({
        id: "policies.floor-help",
        message:
          "Tenants can't block at a lower severity than this. If one tries, this minimum applies.",
        comment: "Help text under an organization minimum.",
      }),
      firstPullLabel: t({
        id: "policies.first-pull-label",
        message: "Check on first pull",
        comment:
          "Label of the switch that checks advisories when a version is first requested.",
      }),
      firstPullHelp: t({
        id: "policies.first-pull-help",
        message:
          "Checks a version's advisories before serving it for the first time, for every advisory source. Applies only while advisory blocking is on.",
        comment: "Help text under the check on first pull switch.",
      }),
      failClosedLabel: t({
        id: "policies.fail-closed-label",
        message: "Fail closed on errors",
        comment:
          "Label of the switch that blocks a version when its first-pull advisory check errors. Fail closed means refuse when a check can't finish.",
      }),
      failClosedHelp: t({
        id: "policies.fail-closed-help",
        message:
          "If the first-pull check errors or times out, Kurra blocks the version. When off, it allows the version. Applies only while the check on first pull is on.",
        comment: "Help text under the fail closed switch.",
      }),
      imageModeLabel: t({
        id: "policies.image-mode-label",
        message: "Container images",
        comment:
          "Label of the setting for what Kurra does with the advisories found in a container image's packages.",
      }),
      imageModeHelp: t({
        id: "policies.image-mode-help",
        message:
          "After an image is cached, Kurra checks the packages in its SBOM against advisory data. Report: findings show on the image's page and in Security advisories. Block: also blocks later pulls when an advisory at or above the block severity has a fix. The first pull is never blocked.",
        comment:
          "Help text under the container images setting. SBOM is a software bill of materials. The block severity is the setting above it.",
      }),
      imageModeValue: (value: string) => {
        switch (value) {
          case "off":
            return t({
              id: "policies.image-mode-off",
              message: "Off",
              comment:
                "Container images setting: their packages aren't checked.",
            });
          case "block":
            return t({
              id: "policies.image-mode-block",
              message: "Block",
              comment:
                "Container images setting: report findings and refuse later pulls of an image with a blocking one.",
            });
          default:
            return t({
              id: "policies.image-mode-report",
              message: "Report",
              comment:
                "Container images setting: check their packages and show the findings, without refusing pulls.",
            });
        }
      },
      imageBlockUnknownLabel: t({
        id: "policies.image-block-unknown-label",
        message: "Block images on advisories with no severity",
        comment:
          "Label of the switch that lets an advisory whose source gives no severity refuse a container image pull.",
      }),
      imageBlockUnknownHelp: t({
        id: "policies.image-block-unknown-help",
        message:
          "Some advisories have no severity. When on, Block mode also blocks an image for one of these if it has a fix. When off, they never block.",
        comment:
          "Help text under the switch for container image advisories with no severity.",
      }),
      ecosystemName,
      ecosystemLabel: (eco: string) =>
        t({
          id: "policies.ecosystem-label",
          message: `${{ eco }} access`,
          comment:
            "Label of the switch that allows or turns off an ecosystem. The placeholder is an ecosystem name such as npm or PyPI.",
        }),
      ecosystemHelp: (eco: string) =>
        t({
          id: "policies.ecosystem-help",
          message: `When off, Kurra refuses every ${{ eco }} request through this tenant.`,
          comment:
            "Help text under an ecosystem switch at tenant level. The placeholder is an ecosystem name.",
        }),
      ecosystemOrgHelp: (eco: string) =>
        t({
          id: "policies.ecosystem-org-help",
          message: `When off, Kurra refuses every ${{ eco }} request in every tenant of the organization. This list replaces each tenant's own list.`,
          comment:
            "Help text under an ecosystem switch at organization level. The placeholder is an ecosystem name.",
        }),
      ecosystemAllowed: t({
        id: "policies.ecosystem-allowed",
        message: "Allowed",
        comment: "Value of an ecosystem that tenants can use.",
      }),
      ecosystemOff: t({
        id: "policies.ecosystem-off",
        message: "Turned off",
        comment:
          "Value of an ecosystem that is turned off, so requests for it are refused.",
      }),
      on: t({
        id: "policies.on",
        message: "On",
        comment: "Value of a setting that is turned on.",
      }),
      off: t({
        id: "policies.off",
        message: "Off",
        comment: "Value of a setting that is turned off.",
      }),

      severityLabel: (value: string) => {
        switch (value) {
          case NO_FLOOR:
            return t({
              id: "policies.severity-none",
              message: "No minimum",
              comment:
                "Option for an organization that sets no minimum threshold, so tenants can choose any.",
            });
          case "low":
            return t({
              id: "policies.severity-low",
              message: "Low",
              comment: "Advisory severity level.",
            });
          case "moderate":
            return t({
              id: "policies.severity-moderate",
              message: "Moderate",
              comment: "Advisory severity level.",
            });
          case "high":
            return t({
              id: "policies.severity-high",
              message: "High",
              comment: "Advisory severity level.",
            });
          case "critical":
            return t({
              id: "policies.severity-critical",
              message: "Critical",
              comment: "Advisory severity level.",
            });
          default:
            return value;
        }
      },

      readOnlyNoWrite: t({
        id: "policies.read-only-no-write",
        message:
          "Changing tenant settings needs the settings:write permission.",
        comment:
          "Why the form can't be edited. settings:write is a permission key and stays as written.",
      }),
      readOnlyOrgNoWrite: t({
        id: "policies.read-only-org-no-write",
        message:
          "Changing organization settings needs the org_settings:write permission, which only the owner organization role includes.",
        comment:
          "Why the form can't be edited. org_settings:write is a permission key and stays as written. Owner is the name of an organization role.",
      }),
      orgUnreadable: t({
        id: "policies.org-unreadable",
        message:
          "Organization minimums aren't shown, because viewing them needs an organization role. They still apply when you save. An organization owner can grant you a role.",
        comment:
          "Information shown above the form when the person can't read the organization's settings. An organization role (owner, auditor or viewer) is separate from the role in a tenant.",
      }),
      advisoryLockedTitle: t({
        id: "policies.advisory-locked-title",
        message: "Advisory checks aren't in your plan",
        comment:
          "Heading of the locked state that replaces the advisory settings.",
      }),
      advisoryLockedDescription: t({
        id: "policies.advisory-locked-description",
        message:
          "Without them, Kurra doesn't block packages for advisories. Ecosystem access still applies.",
        comment: "Body of the locked state for advisory checks.",
      }),
      belowMinimum: t({
        id: "policies.below-minimum",
        message: "Less severe than the organization's minimum.",
        comment:
          "Why a severity option can't be chosen: it applies to less severe advisories than the organization's minimum threshold.",
      }),
      advisoryFeature: t({
        id: "policies.advisory-feature",
        message: "Advisory checks",
        comment:
          "Name of the locked feature, followed by the plan that includes it.",
      }),
      advisoryLicenseNeed: t({
        id: "policies.advisory-license-need",
        message: "Enterprise",
        comment: "Name of the plan that includes advisory checks.",
      }),
      noPermissionTitle: t({
        id: "policies.no-permission-title",
        message: "You can't view these settings",
        comment: "Heading shown when the person lacks the read permission.",
      }),
      noPermissionDescription: t({
        id: "policies.no-permission-description",
        message:
          "Viewing advisory and ecosystem settings needs the settings:read permission on this tenant. Ask an organization owner to grant it.",
        comment:
          "Body shown when the person lacks the read permission. settings:read is a permission key and stays as written.",
      }),
      loadFailedTitle: t({
        id: "policies.load-failed-title",
        message: "Couldn't load settings.",
        comment:
          "First sentence of the error shown when the settings can't be loaded. The reason follows it.",
      }),
      retry: t({
        id: "policies.retry",
        message: "Try again",
        comment: "Button that loads the settings again after an error.",
      }),
      loading: t({
        id: "policies.loading",
        message: "Loading settings",
        comment: "Accessible name of the loading indicator.",
      }),

      saved: t({
        id: "policies.saved",
        message: "Settings saved",
        comment: "Notification after the settings are saved.",
      }),
      notSaved: t({
        id: "policies.not-saved",
        message: "Not saved. Your changes are still here.",
        comment:
          "Shown when the person cancels the confirmation, so nothing was saved and the edits remain.",
      }),
      saveFailed: (reason: string) =>
        t({
          id: "policies.save-failed",
          message: `Couldn't save the settings. ${{ reason }}`,
          comment:
            "Error when saving fails. The placeholder is a sentence that explains why and what to do.",
        }),
      belowFloor: (floor: string) =>
        t({
          id: "policies.below-floor-block",
          message: `The block threshold can't be less severe than the organization's minimum of ${{ floor }}. Choose ${{ floor }} or a more severe level.`,
          comment:
            "Error when a tenant's block threshold is below the organization's minimum. The placeholder is a severity level.",
        }),
      resetFailed: (reason: string) =>
        t({
          id: "policies.reset-failed",
          message: `Couldn't reset the setting. ${{ reason }}`,
          comment:
            "Error when a setting can't be reset to its inherited value. The placeholder is a sentence that explains why and what to do.",
        }),

      looserTitle: t({
        id: "policies.looser-title",
        message: "Save looser settings?",
        comment:
          "Title of the confirmation shown when a change lets more packages through or runs fewer checks.",
      }),
      looserEffect: t({
        id: "policies.looser-effect",
        message:
          "These changes let more packages through or run fewer checks. They apply to this tenant as soon as you save, and the audit log records them. You can change them back later.",
        comment: "Body of the looser settings confirmation.",
      }),
      looserConfirm: t({
        id: "policies.looser-confirm",
        message: "Save looser settings",
        comment: "Confirm button of the looser settings confirmation.",
      }),
      looserScope: (name: string) =>
        t({
          id: "policies.looser-scope",
          message: `Tenant ${{ name }}`,
          comment:
            "Chip in the confirmation that says which tenant is affected. The placeholder is a tenant name.",
        }),
      orgTitle: t({
        id: "policies.org-title",
        message: "Save organization settings?",
        comment:
          "Title of the confirmation shown before organization settings are saved.",
      }),
      orgEffectApplies: (tenants: number) =>
        t({
          id: "policies.org-effect-applies",
          message: plural(tenants, {
            one: "These settings apply to # tenant as soon as you save.",
            other: "These settings apply to # tenants as soon as you save.",
          }),
          comment:
            "First sentence of the organization confirmation. # is the number of tenants in the organization.",
        }),
      orgEffectRules: t({
        id: "policies.org-effect-rules",
        message:
          "A tenant that blocks at a lower severity than a minimum gets the minimum instead, and an ecosystem list replaces each tenant's own list.",
        comment:
          "Second sentence of the organization confirmation. It explains how organization values affect tenant values.",
      }),
      orgEffectAudit: t({
        id: "policies.org-effect-audit",
        message: "The audit log records the change.",
        comment: "Third sentence of the organization confirmation.",
      }),
      orgConfirm: t({
        id: "policies.org-confirm",
        message: "Save for all tenants",
        comment: "Confirm button of the organization settings confirmation.",
      }),
      orgScope: (name: string) =>
        t({
          id: "policies.org-scope",
          message: `Organization ${{ name }}`,
          comment:
            "Chip in the confirmation that says which organization is affected. The placeholder is an organization name.",
        }),

      coverageHeading: t({
        id: "policies.coverage-heading",
        message: "Which ecosystems each control covers",
        comment:
          "Heading of the table that shows, for every ecosystem, which security controls apply to it.",
      }),
      coverageDescription: t({
        id: "policies.coverage-description",
        message:
          "Each cell shows whether the ecosystem offers a mechanism and whether Kurra uses it. A dash means the ecosystem has none. A gap means it has one and Kurra does not use it. A setting for a control does nothing in either.",
        comment:
          "Text under the heading of the control coverage table. It is the legend: a dash means the ecosystem offers no such mechanism, and a gap means it offers one that Kurra does not use.",
      }),
      coverageEcosystem: t({
        id: "policies.coverage-ecosystem",
        message: "Ecosystem",
        comment: "Heading of the first column of the control coverage table.",
      }),
      coverageControl: (control: ControlId) => {
        switch (control) {
          case "reputation":
            return t({
              id: "policies.coverage-control-reputation",
              message: "Name reputation",
              comment:
                "Column heading: the check that refuses a package whose name resembles a well-known one.",
            });
          case "minimum_age":
            return t({
              id: "policies.coverage-control-minimum-age",
              message: "Minimum release age",
              comment:
                "Column heading: the check that holds back versions published too recently.",
            });
          case "advisory":
            return t({
              id: "policies.coverage-control-advisory",
              message: "Advisory blocking",
              comment:
                "Column heading: the check that refuses versions a known vulnerability advisory names.",
            });
          case "license":
            return t({
              id: "policies.coverage-control-license",
              message: "License policy",
              comment:
                "Column heading: the check that refuses packages by license.",
            });
          case "registry_signature":
            return t({
              id: "policies.coverage-control-registry-signature",
              message: "Registry signature",
              comment:
                "Column heading: the check of a file against the signature or checksum its registry publishes.",
            });
          case "build_attestation":
            return t({
              id: "policies.coverage-control-build-attestation",
              message: "Build attestation",
              comment:
                "Column heading: the check of a file against the signed statement of how it was built.",
            });
          case "digest":
            return t({
              id: "policies.coverage-control-digest",
              message: "Digest check",
              comment:
                "Column heading: the check that refuses a file whose bytes do not match the digest its registry publishes.",
            });
        }
      },
      coverageLevel: (level: CoverageLevel) => {
        switch (level) {
          case "covered":
            return t({
              id: "policies.coverage-level-covered",
              message: "Covered",
              comment:
                "Cell of the control coverage table: the control runs for this ecosystem.",
            });
          case "partial":
            return t({
              id: "policies.coverage-level-partial",
              message: "Covered in part",
              comment:
                "Cell of the control coverage table: the control runs for some of this ecosystem's files.",
            });
          case "not_covered":
            return t({
              id: "policies.coverage-level-not-covered",
              message: "Not covered",
              comment:
                "Cell of the control coverage table: the control does not run for this ecosystem.",
            });
        }
      },
      coverageNotCovered: (cause: CoverageCause | undefined) => {
        switch (cause) {
          case "kurra":
            return t({
              id: "policies.coverage-not-covered-gap",
              message: "Gap: the ecosystem has this and Kurra does not use it",
              comment:
                "Words for assistive technology in a cell of the control coverage table: the control does not run, and the ecosystem offers a mechanism that Kurra does not use.",
            });
          case "ecosystem":
            return t({
              id: "policies.coverage-not-covered-ecosystem",
              message: "Not offered: the ecosystem has no such mechanism",
              comment:
                "Words for assistive technology in a cell of the control coverage table: the control does not run, because the ecosystem has no mechanism for it.",
            });
          default:
            return t({
              id: "policies.coverage-not-covered-unspecified",
              message: "Not covered",
              comment:
                "Words for assistive technology in a cell of the control coverage table: the control does not run for this ecosystem, and no cause is given.",
            });
        }
      },
      coverageGap: t({
        id: "policies.coverage-gap",
        message: "Gap",
        comment:
          "Short label beside the warning mark in a cell of the control coverage table: the ecosystem offers this and Kurra does not use it.",
      }),
      coverageNeedExplained: (need: CoverageNeed) => {
        switch (need) {
          case "keys":
            return t({
              id: "policies.coverage-need-keys-explained",
              message:
                "Needs public keys registered on the registry. Nothing is judged until they are.",
              comment:
                "Legend line beside a key glyph under the control coverage table, and words for assistive technology in a cell: the check compares against public keys the tenant registers on the registry.",
            });
          case "public_upstream":
            return t({
              id: "policies.coverage-need-public-upstream-explained",
              message:
                "Runs only when the upstream is the ecosystem's public registry.",
              comment:
                "Legend line beside a globe glyph under the control coverage table, and words for assistive technology in a cell: the evidence is published only by the ecosystem's public registry.",
            });
          case "enterprise":
            return t({
              id: "policies.coverage-need-enterprise-explained",
              message: "Part of the enterprise build.",
              comment:
                "Words for assistive technology in a cell of the control coverage table: the check needs an enterprise build.",
            });
        }
      },
      coverageInPart: t({
        id: "policies.coverage-in-part",
        message: "In part",
        comment:
          "Short label beside the tick in a cell of the control coverage table: the control runs for some of this ecosystem's files, not all.",
      }),
      coverageTableName: t({
        id: "policies.coverage-table-name",
        message: "Control coverage by ecosystem",
        comment: "Accessible name of the control coverage table.",
      }),
      coveragePartialNote: (eco: string, control: string, detail: string) =>
        t({
          id: "policies.coverage-partial-note",
          message: `${{ eco }}, ${{ control }}: ${{ detail }}`,
          comment:
            "Line under the control coverage table that says what part of an ecosystem a control covers, or what a gap is: what the ecosystem offers that Kurra does not use. The placeholders are an ecosystem name, a control name and the server's own explanation.",
        }),
    };
  }, [t]);
}
