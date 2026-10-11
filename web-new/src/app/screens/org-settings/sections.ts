// The section registry of Organization > Settings. The page draws, orders and guards every section from this list, so a
// section is added here and nowhere else: one entry, plus the section's own folder next to this file. See ./README.md
// ("Adding a section") for the contract.
import { msg } from "@lingui/core/macro";

import { linkForId } from "../../layout/nav";
import { General } from "./general/general";
import { Limits } from "./limits/limits";
import {
  NETWORK_ALLOWLIST_READ,
  NetworkAllowlist,
} from "./network-allowlist/network-allowlist";
import type { OrgSettingsSection } from "./section-access";
import { ORGANIZATIONS_READ, ORG_SETTINGS_READ } from "./section-permissions";
import { Sso } from "./sso/sso";
import { SSO_READ } from "./sso/sso-model";
import { WI_READ } from "./workload-identity/workload-identity-model";
import { WorkloadIdentity } from "./workload-identity/workload-identity";

/**
 * In page order, which is also the order of the section list: who the organization is first, what changes least
 * and carries least risk, then the operational limits. A section that adds access paths (single sign-on, network
 * allowlist, workload identity) goes after these.
 */
export const ORG_SETTINGS_SECTIONS: readonly OrgSettingsSection[] = [
  {
    id: "general",
    label: msg({
      id: "org-settings.section-general",
      message: "General",
      comment:
        "Heading of the section of the Organization settings page that holds the organization's name and identifiers. It is also the label of its link in the section list.",
    }),
    description: msg({
      id: "org-settings.section-general-description",
      message:
        "The organization's name and the identifiers to quote to support.",
      comment:
        "Sentence under the General heading of the Organization settings page.",
    }),
    requires: { permission: ORGANIZATIONS_READ },
    component: General,
  },
  {
    id: "limits",
    label: msg({
      id: "org-settings.section-limits",
      message: "Operational limits",
      comment:
        "Heading of the section of the Organization settings page that holds limits applying to every tenant, such as the token lifetime ceiling. It is also the label of its link in the section list.",
    }),
    description: msg({
      id: "org-settings.section-limits-description",
      message:
        "Limits that apply to every tenant of the organization. A tenant may go below them, never above.",
      comment:
        "Sentence under the Operational limits heading of the Organization settings page. A tenant is a team or business unit inside the organization.",
    }),
    requires: { permission: ORG_SETTINGS_READ },
    component: Limits,
  },
  {
    id: "sso",
    label: msg({
      id: "org-settings.section-sso",
      message: "Single sign-on",
      comment:
        "Heading of the section of the Organization settings page where identity provider connections and the rules that map people to tenants and roles are managed. It is also the label of its link in the section list.",
    }),
    description: msg({
      id: "org-settings.section-sso-description",
      message:
        "Let people sign in with your identity provider, and decide which tenants and roles they get from their groups.",
      comment:
        "Sentence under the Single sign-on heading of the Organization settings page. A tenant is a team or business unit inside the organization.",
    }),
    requires: {
      permission: SSO_READ,
      entitlement: "sso",
      edition: ["enterprise", "saas"],
    },
    component: Sso,
  },
  {
    id: "network-allowlist",
    label: msg({
      id: "org-settings.section-network-allowlist",
      message: "Network allowlist",
      comment:
        "Heading of the section of the Organization settings page that lists the private address ranges and hostnames the organization allows kurra to reach. It is also the label of its link in the section list.",
    }),
    description: msg({
      id: "org-settings.section-network-allowlist-description",
      message:
        "Private addresses are blocked by default. List the ranges and hostnames of your own internal registries to allow them.",
      comment:
        "Sentence under the Network allowlist heading of the Organization settings page.",
    }),
    requires: {
      permission: NETWORK_ALLOWLIST_READ,
      entitlement: "private_network_allowlist",
      edition: ["enterprise"],
    },
    component: NetworkAllowlist,
  },
  {
    id: "workload-identity",
    label: msg({
      id: "org-settings.section-workload-identity",
      message: "Workload identity (CI)",
      comment:
        "Heading of the section of the Organization settings page where CI jobs are trusted to get short-lived tokens without a stored secret. It is also the label of its link in the section list. CI is continuous integration, the build system that runs jobs for a repository.",
    }),
    description: msg({
      id: "org-settings.section-workload-identity-description",
      message:
        "Let CI jobs trade their platform's identity for a short-lived kurra token, with no secret stored in CI.",
      comment:
        "Sentence under the Workload identity heading of the Organization settings page. CI is continuous integration.",
    }),
    lockedFeature: msg({
      id: "org-settings.section-workload-identity-feature",
      message: "Workload identity",
      comment:
        "Name of the feature shown in the locked state of the Workload identity section, which says the plan does not include it.",
    }),
    requires: { permission: WI_READ, entitlement: "workload_identity" },
    component: WorkloadIdentity,
  },
];

/** The id of the network allowlist section, which the section that holds it registers under this id. */
export const NETWORK_ALLOWLIST_SECTION = "network-allowlist";

const registered = (id: string) =>
  ORG_SETTINGS_SECTIONS.some((s) => s.id === id);

/**
 * The address of a section of this page, or undefined while the page or the section does not exist, so a screen that
 * links to a section never links to nothing. `settingsSectionHref(NETWORK_ALLOWLIST_SECTION)` is what the mirrors
 * page links to for the private-network refusal.
 */
export function settingsSectionHref(id: string): string | undefined {
  const page = linkForId("organization.settings");
  return page !== undefined && registered(id) ? `${page}#${id}` : undefined;
}
