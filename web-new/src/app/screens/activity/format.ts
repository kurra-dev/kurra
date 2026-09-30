/**
 * Turns a dot and underscore namespaced audit action ("tenant.member.grant") into a readable label without a
 * lookup table: "Tenant member grant". The raw code stays visible in the row detail and in the export.
 */
export function formatAuditAction(action: string): string {
  const spaced = action.replace(/[._]/g, " ").trim();
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}
