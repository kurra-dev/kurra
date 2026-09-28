// Shared formatting helpers for every audit/activity-trail screen —
// the personal Account Activity tab (screens/account-activity.tsx) and
// the org-wide Activity feed (screens/org/activity-panel.tsx) both
// render the same underlying audit.Event shape and need the same two
// conversions; extracted here rather than duplicated across both.

// formatAuditAction turns a dot/underscore-namespaced audit action
// (e.g. "tenant.member.grant", audit.Event.Action's own convention —
// see internal/audit/audit.go) into a readable label without a
// per-action lookup table: "Tenant member grant". Good enough for an
// activity feed; the raw action string is still visible via the row's
// own data if a reader needs the exact value.
export function formatAuditAction(action: string): string {
  const spaced = action.replace(/[._]/g, " ");
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

// dateInputToRFC3339 turns a bare <input type="date"> value ("YYYY-MM-DD")
// into the RFC3339 instant the API's from/to filters expect — the
// start (or, for `to`, the end) of that calendar day in UTC. There's
// no per-user timezone preference recorded anywhere else in the
// console, so UTC calendar days is the simplest consistent choice
// rather than guessing the viewer's local zone.
export function dateInputToRFC3339(
  value: string,
  boundary: "start" | "end",
): string | undefined {
  if (!value) return undefined;
  const suffix = boundary === "start" ? "T00:00:00Z" : "T23:59:59Z";
  return new Date(value + suffix).toISOString();
}
