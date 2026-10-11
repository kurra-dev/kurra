export type InlineAlertTone = "info" | "success" | "warning" | "error";
export type InlineAlertInsertion = "static" | "dynamic" | "after-action";
export type InlineAlertRole = "status" | "alert" | undefined;

/** Pure (ALT-05). */
export function inlineAlertRole(
  tone: InlineAlertTone,
  insertion: InlineAlertInsertion,
): InlineAlertRole {
  if (insertion === "static") return undefined;
  if (insertion === "dynamic") return "status";
  return tone === "error" || tone === "warning" ? "alert" : "status";
}
