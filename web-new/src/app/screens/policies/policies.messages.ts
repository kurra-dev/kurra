import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import {
  ECOSYSTEM_NAMES,
  type Ecosystem,
} from "@/components/ecosystem-tile/ecosystem-tile.registry";

import { NO_FLOOR, type SourceId } from "./policy-model";

export type PoliciesMessages = ReturnType<typeof usePoliciesMessages>;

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
        message: "Policies | kurra",
        comment: "Browser tab title. kurra is the product name.",
      }),
      routeKey: "compliance/policies",
      description: t({
        id: "policies.description",
        message:
          "Set which advisories quarantine or block a package, how long a version must have been published before it can be used, and which ecosystems this tenant can use. Advisory checks include npm, Go, Cargo, Maven and NuGet. Other ecosystems aren't listed here.",
        comment:
          "Page description under the heading. Ecosystem names are product names and stay as written.",
      }),

      levelLabel: t({
        id: "policies.level-label",
        message: "Settings level",
        comment:
          "Accessible name of the switch that chooses between this tenant's settings and the organization's settings.",
      }),
      levelTenant: t({
        id: "policies.level-tenant",
        message: "This tenant",
        comment:
          "Option that shows the settings of the tenant the person is working in.",
      }),
      levelOrganization: t({
        id: "policies.level-organization",
        message: "Organization",
        comment: "Option that shows the organization's settings.",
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
      comparisonCaption: (name: string) =>
        t({
          id: "policies.comparison-caption",
          message: `Effective settings for the ${{ name }} tenant`,
          comment:
            "Caption of the table that compares organization values with the tenant's effective values. The placeholder is a tenant name, followed by the word tenant.",
        }),

      groupEcosystems: t({
        id: "policies.group-ecosystems",
        message: "Ecosystem access",
        comment:
          "Heading of the group of switches that allow or turn off each ecosystem.",
      }),
      groupMinAge: t({
        id: "policies.group-min-age",
        message: "Minimum release age",
        comment:
          "Heading of the group of settings that hold back versions published too recently.",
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
          "Hides versions published more recently than this from package listings, so tools pick an older one, and refuses to download them. Leave it empty for no minimum.",
        comment: "Help text under the minimum age in days, at tenant level.",
      }),
      minAgeDaysOrgHelp: t({
        id: "policies.min-age-days-org-help",
        message:
          "Hides versions published more recently than this from package listings, so tools pick an older one, and refuses to download them. A tenant can wait longer but not less. Leave it empty for no minimum.",
        comment:
          "Help text under the minimum age in days, at organization level.",
      }),
      minAgeCoverage: t({
        id: "policies.min-age-coverage",
        message:
          "Docker, Helm, apt, RPM, Alpine (apk) and Terraform aren't covered, because their registries don't give a publish time kurra can trust.",
        comment:
          "Added to the help text of the minimum age. The names are product names and stay as written.",
      }),
      minAgeFloorNote: (days: number) =>
        t({
          id: "policies.min-age-floor-note",
          message: plural(days, {
            one: "Your organization requires at least # day.",
            other: "Your organization requires at least # days.",
          }),
          comment:
            "Added to the help text of a minimum age, and shown as the reason a shorter wait can't be chosen. # is a number of days.",
        }),
      minAgeDaysValue: (days: number) =>
        days > 0
          ? daysText(days)
          : t({
              id: "policies.min-age-none",
              message: "No minimum",
              comment:
                "Value of a minimum age that isn't set, so new versions are not held back.",
            }),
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
          "What kurra does with a version whose upstream gives no publish time. Go and Composer report a time that the publisher sets, which can be backdated.",
        comment:
          "Help text under the unknown age setting. Go and Composer are product names.",
      }),
      minAgeActionLabel: (value: string) => {
        switch (value) {
          case "block":
            return t({
              id: "policies.min-age-action-block",
              message: "Block",
              comment:
                "Option that refuses a version when its age is unknown.",
            });
          case "allow":
            return t({
              id: "policies.min-age-action-allow",
              message: "Allow",
              comment: "Option that lets a version through when its age is unknown.",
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
          "When automatic, a version that an advisory names as its fix skips the age check. This covers Cargo, Go, Maven, NuGet and PyPI, where kurra holds advisory data from OSV, and nothing else.",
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
      minAgeLockedTitle: t({
        id: "policies.min-age-locked-title",
        message: "Minimum release age isn't in your plan",
        comment:
          "Heading of the locked state that replaces the minimum release age settings.",
      }),
      minAgeLockedDescription: t({
        id: "policies.min-age-locked-description",
        message:
          "Without it, kurra doesn't hold back versions that were published recently. Advisory checks and ecosystem access still apply.",
        comment: "Body of the locked state for minimum release age.",
      }),
      minAgeFeature: t({
        id: "policies.min-age-feature",
        message: "Minimum release age",
        comment:
          "Name of the locked feature, followed by the plan that includes it.",
      }),
      sourceGroup: (source: SourceId) =>
        source === "npm"
          ? t({
            id: "policies.group-npm",
            message: "npm advisories",
            comment:
              "Heading of the group of settings for the advisory check that uses npm's own advisories. npm is a product name.",
          })
          : t({
            id: "policies.group-osv",
            message: "OSV.dev advisories",
            comment:
              "Heading of the group of settings for the advisory check that uses OSV.dev advisories. OSV.dev is a product name.",
          }),
      sourceName: (source: SourceId) =>
        source === "npm"
          ? t({
            id: "policies.source-npm",
            message: "npm",
            comment:
              "Short name of the npm advisory source, used at the start of a setting label. Product name, keep as written.",
          })
          : t({
            id: "policies.source-osv",
            message: "OSV.dev",
            comment:
              "Short name of the OSV.dev advisory source, used at the start of a setting label. Product name, keep as written.",
          }),

      enabledLabel: (source: string) =>
        t({
          id: "policies.enabled-label",
          message: `${{ source }}: advisory check`,
          comment:
            "Label of the switch that turns an advisory check on or off. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      enabledHelp: (source: SourceId) =>
        source === "npm"
          ? t({
            id: "policies.enabled-help-npm",
            message:
              "Quarantines or blocks npm versions that have an advisory at or above a threshold. When off, kurra doesn't use npm advisories.",
            comment: "Help text under the npm advisory check switch.",
          })
          : t({
            id: "policies.enabled-help-osv",
            message:
              "Quarantines or blocks Cargo, Go, Maven and NuGet versions that have an OSV.dev advisory at or above a threshold. When off, kurra doesn't use OSV.dev advisories.",
            comment:
              "Help text under the OSV.dev advisory check switch. Ecosystem names are product names.",
          }),
      quarantineLabel: (source: string) =>
        t({
          id: "policies.quarantine-label",
          message: `${{ source }}: quarantine threshold`,
          comment:
            "Label of the severity threshold from which versions are quarantined. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      quarantineHelp: t({
        id: "policies.quarantine-help",
        message:
          "A version with an advisory at this severity or higher is quarantined, and clients can't install it. Applies only while the advisory check is on.",
        comment: "Help text under the quarantine threshold.",
      }),
      blockLabel: (source: string) =>
        t({
          id: "policies.block-label",
          message: `${{ source }}: block threshold`,
          comment:
            "Label of the severity threshold from which versions are blocked. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      blockHelp: t({
        id: "policies.block-help",
        message:
          "A version with an advisory at this severity or higher is blocked. kurra ignores a block threshold that applies to less severe advisories than the quarantine threshold.",
        comment: "Help text under the block threshold.",
      }),
      floorQuarantineLabel: (source: string) =>
        t({
          id: "policies.floor-quarantine-label",
          message: `${{ source }}: minimum quarantine threshold`,
          comment:
            "Label of the organization's lowest allowed quarantine threshold. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      floorBlockLabel: (source: string) =>
        t({
          id: "policies.floor-block-label",
          message: `${{ source }}: minimum block threshold`,
          comment:
            "Label of the organization's lowest allowed block threshold. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      inheritedReason: t({
        id: "policies.inherited-reason",
        message: "Inherited from the organization. Choose Override to edit.",
        comment:
          "Why a value can't be edited yet. Override is the name of a button on the same row.",
      }),
      lockedReason: t({
        id: "policies.locked-reason",
        message: "The organization sets this value. A tenant can't change it.",
        comment: "Why a value can't be edited at all.",
      }),
      floorNote: (value: string) =>
        t({
          id: "policies.floor-note",
          message: `The organization sets a minimum of ${{ value }}.`,
          comment:
            "Added to the help text of a threshold. The placeholder is a severity level, for example Moderate.",
        }),
      floorHelp: t({
        id: "policies.floor-help",
        message:
          "A tenant threshold that applies to less severe advisories than this minimum isn't allowed. kurra uses the minimum instead.",
        comment: "Help text under an organization minimum.",
      }),
      firstPullLabel: (source: string) =>
        t({
          id: "policies.first-pull-label",
          message: `${{ source }}: check on first pull`,
          comment:
            "Label of the switch that checks advisories when a version is first requested. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      firstPullHelp: (source: SourceId) =>
        source === "npm"
          ? t({
            id: "policies.first-pull-help-npm",
            message:
              "Checks a version's npm advisories before serving it for the first time. Applies to mirrors of the public npm registry, and only while the advisory check is on.",
            comment: "Help text under the npm check on first pull switch.",
          })
          : t({
            id: "policies.first-pull-help-osv",
            message:
              "Checks a version's OSV.dev advisories before serving it for the first time. Applies only while the advisory check is on.",
            comment:
              "Help text under the OSV.dev check on first pull switch.",
          }),
      failClosedLabel: (source: string) =>
        t({
          id: "policies.fail-closed-label",
          message: `${{ source }}: fail closed on errors`,
          comment:
            "Label of the switch that blocks a version when its first-pull advisory check errors. Fail closed means refuse when a check can't finish. The placeholder is the advisory source, npm or OSV.dev.",
        }),
      failClosedHelp: t({
        id: "policies.fail-closed-help",
        message:
          "If the first-pull check errors or times out, kurra blocks the version. When off, it allows the version. Applies only while the check on first pull is on.",
        comment: "Help text under the fail closed switch.",
      }),
      ecosystemName: (eco: string) => ECOSYSTEM_NAMES[eco as Ecosystem] ?? eco,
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
          message: `When off, kurra refuses every ${{ eco }} request through this tenant.`,
          comment:
            "Help text under an ecosystem switch at tenant level. The placeholder is an ecosystem name.",
        }),
      ecosystemOrgHelp: (eco: string) =>
        t({
          id: "policies.ecosystem-org-help",
          message: `When off, kurra refuses every ${{ eco }} request in every tenant of the organization. This list replaces each tenant's own list.`,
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
      readOnlyNoRaw: t({
        id: "policies.read-only-no-raw",
        message:
          "This tenant's own values can't be read, so editing isn't available. Saving could copy organization values into the tenant.",
        comment: "Why the form can't be edited.",
      }),
      orgUnreadable: t({
        id: "policies.org-unreadable",
        message:
          "Organization minimums aren't shown, because viewing them needs an organization role. They still apply when you save. An organization owner can grant you a role.",
        comment:
          "Information shown above the form when the person can't read the organization's settings. An organization role (owner, auditor or viewer) is separate from the role in a tenant.",
      }),
      orgLevelUnavailable: t({
        id: "policies.org-level-unavailable",
        message:
          "Organization policies need an organization role, so this tenant's policies are shown instead. An organization owner can grant you a role.",
        comment:
          "Information shown when a link asked for the organization's policies and the person has no organization role. An organization role (owner, auditor or viewer) is separate from the role in a tenant.",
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
          "Without them, kurra doesn't quarantine or block packages for advisories. Ecosystem access still applies.",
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
      belowFloor: (
        source: string,
        field: "quarantine" | "block",
        floor: string,
      ) =>
        field === "block"
          ? t({
            id: "policies.below-floor-block",
            message: `The ${{ source }} block threshold can't be less severe than the organization's minimum of ${{ floor }}. Choose ${{ floor }} or a more severe level.`,
            comment:
              "Error when a tenant's block threshold is below the organization's minimum. The first placeholder is the advisory source, the second a severity level.",
          })
          : t({
            id: "policies.below-floor-quarantine",
            message: `The ${{ source }} quarantine threshold can't be less severe than the organization's minimum of ${{ floor }}. Choose ${{ floor }} or a more severe level.`,
            comment:
              "Error when a tenant's quarantine threshold is below the organization's minimum. The first placeholder is the advisory source, the second a severity level.",
          }),
      blockBelowQuarantine: (source: string) =>
        t({
          id: "policies.block-below-quarantine",
          message: `The ${{ source }} block threshold can't be less severe than its quarantine threshold. Choose the same severity or a more severe one for blocking.`,
          comment:
            "Error when the block threshold applies to less severe advisories than the quarantine threshold. The placeholder is the advisory source.",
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
          "A minimum replaces any tenant threshold that applies to less severe advisories, and an ecosystem list replaces each tenant's own list.",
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
    };
  }, [t]);
}
