import type { OrgMember } from "../../lib/types-activity";
import { formatAuditAction } from "./format";

/** MNU-02: a menu holds 12 items before search is added. */
export const SEARCH_FROM = 13;

export interface FilterOption {
  value: string;
  label: string;
  /** Extra text the menu search matches (the raw action code, an id). */
  keywords?: string;
}

/** The label of the chosen value; a value no longer among the options (a link, a changed scope) shows as is, never as "all". */
export function chosenLabel(
  options: readonly FilterOption[],
  current: string | null | undefined,
  allLabel: string,
): string {
  if (!current) return allLabel;
  return options.find((o) => o.value === current)?.label ?? current;
}

/** The action filter: the actions present in the current scope (the API's `available_actions`), readable, searchable by code. */
export function actionOptions(
  available: readonly string[],
  selected: readonly string[],
): FilterOption[] {
  const codes = [
    ...selected.filter((c) => !available.includes(c)),
    ...available,
  ];
  return codes.map((code) => ({
    value: code,
    label: formatAuditAction(code),
    keywords: code,
  }));
}

/**
 * The user filter. An event's actor is a tenant-scoped user id, so a person is one option per tenant
 * account: with a tenant chosen, the option is that tenant's account; otherwise their first one.
 */
export function userOptions(
  members: readonly OrgMember[],
  tenants: readonly string[],
): FilterOption[] {
  return members.flatMap((m) => {
    const account =
      tenants.length > 0
        ? m.tenants.find((x) => tenants.includes(x.tenant_id))
        : m.tenants[0];
    return account
      ? [{ value: account.user_id, label: m.email, keywords: account.user_id }]
      : [];
  });
}

/** Every actor id of every member: the table names a row's actor from any of a person's accounts. */
export function actorNames(members: readonly OrgMember[]): Map<string, string> {
  return new Map(
    members.flatMap((m) => m.tenants.map((x) => [x.user_id, m.email] as const)),
  );
}
