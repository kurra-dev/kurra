/** The page's one search parameter: `form=token` shows the create token page in place of the sections. */
export interface AccountSearch {
  form?: "token";
}

export function validateAccountSearch(
  raw: Record<string, unknown>,
): AccountSearch {
  return raw.form === "token" ? { form: "token" } : {};
}
