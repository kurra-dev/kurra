// The organization name rules: the server's (internal/api/organizations.go: trimmed, 1 to 80 characters), mirrored so
// the form says so before sending.
export const NAME_MAX = 80;

export type NameProblem = "required" | "too-long";

export function validateOrgName(raw: string): NameProblem | undefined {
  const name = raw.trim();
  if (name === "") return "required";
  if ([...name].length > NAME_MAX) return "too-long";
  return undefined;
}

/** True when saving would change anything. */
export function nameChanged(draft: string, saved: string): boolean {
  return draft.trim() !== saved;
}
