// What a section needs and how the page treats it for the person looking at it. Pure: the page, the anchor list and the
// tests all read the same answer.
import type { ComponentType } from "react";
import type { MessageDescriptor } from "@lingui/core";

import type { Edition, Entitlements } from "../../lib/types-shell";

/** The plan flags: the boolean keys of the entitlements. */
export type PlanFlag = {
  [K in keyof Entitlements]: Entitlements[K] extends boolean ? K : never;
}[keyof Entitlements];

export interface SectionRequires {
  /** The organization permission that lets a person read the section. Without it the section is left out entirely. */
  permission?: string;
  /** The plan flag the section's feature needs. Without it the section stays, as a locked state naming the feature. */
  entitlement?: PlanFlag;
  /** The editions that offer the feature at all. On any other the section is replaced by a note saying so. */
  edition?: readonly Edition[];
}

/**
 * The page's URL search params as plain strings. A section keeps the state of its drawers and dialogs here, one key per
 * overlay, every key prefixed with the section's own name (`sso`, `ssoNew`, ...), so sections never collide.
 */
export type OrgSettingsSearch = Readonly<Record<string, string | undefined>>;

/** Changes some of the page's search params (an `undefined` value removes one). `replace` swaps the history entry. */
export type OrgSettingsSearchChange = (
  patch: Record<string, string | undefined>,
  options?: { replace?: boolean },
) => void;

/** What a section component receives. */
export interface OrgSettingsSectionProps {
  /** The page's search params. Absent when the page is not routed (a test): a section then keeps its overlay state itself. */
  search?: OrgSettingsSearch | undefined;
  onSearchChange?: OrgSettingsSearchChange | undefined;
  /** The unsaved-changes bridge: sections that save with a form hand it to `SaveForm`. */
  navigationBlocker?: NavigationBlockerState | undefined;
  /** Called whenever the section gains or loses unsaved changes (the page keeps one guard for all sections). */
  onDirtyChange: (dirty: boolean) => void;
  /** The section's own ID, for its heading's anchor. */
  sectionId: string;
}

/** The router's blocker as a plain state: blocked while a navigation waits for an answer. */
export type NavigationBlockerState = {
  state: "blocked" | "unblocked";
  proceed?: () => void;
  reset?: () => void;
};

export interface OrgSettingsSection {
  /** The anchor and the `#fragment` of the section. Stable: other pages link to it. */
  id: string;
  /** The heading, and the entry in the section list. */
  label: MessageDescriptor;
  /** One sentence under the heading. */
  description: MessageDescriptor;
  requires: SectionRequires;
  /** The feature named by the locked state. Defaults to the label. */
  lockedFeature?: MessageDescriptor;
  component: ComponentType<OrgSettingsSectionProps>;
}

export type SectionStatus =
  /** Drawn normally. */
  | "ready"
  /** The plan lacks the feature: drawn as a locked state. */
  | "locked"
  /** This edition does not offer the feature: only a note, no section. */
  | "edition-unavailable"
  /** The person cannot read it: left out. */
  | "omitted";

export interface SectionAccess {
  permissions: readonly string[];
  /** Null or undefined while the plan is unknown (loading, or not readable): nothing is marked locked. */
  entitlements: Entitlements | null | undefined;
}

export function sectionStatus(
  section: OrgSettingsSection,
  access: SectionAccess,
): SectionStatus {
  const { permission, entitlement, edition } = section.requires;
  if (permission && !access.permissions.includes(permission)) return "omitted";
  const current = access.entitlements?.edition;
  if (edition && current !== undefined && !edition.includes(current))
    return "edition-unavailable";
  if (
    entitlement &&
    access.entitlements !== null &&
    access.entitlements !== undefined &&
    access.entitlements[entitlement] !== true
  )
    return "locked";
  return "ready";
}

export interface ResolvedSection {
  section: OrgSettingsSection;
  status: SectionStatus;
}

/** Every section with its status, in registry order. */
export function resolveSections(
  sections: readonly OrgSettingsSection[],
  access: SectionAccess,
): ResolvedSection[] {
  return sections.map((section) => ({
    section,
    status: sectionStatus(section, access),
  }));
}
