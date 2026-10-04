import { actionLabel } from "./activity.messages";

/**
 * The readable name of an audit action ("tenant.member.grant" becomes "Member added with a role"), in the active
 * language. A code with no name shows as it is. The raw code stays visible in the row detail and in the export.
 */
export function formatAuditAction(action: string): string {
  return actionLabel(action);
}
