/** The URL's params, every one optional: the bare route shows the first role. */
export interface RolesSearch {
  /** The selected role's id. */
  role?: string;
  /** Searches roles by name, description and the permissions they grant; also narrows the open role's permissions. */
  q?: string;
  /** The open form: a new role, or the selected custom role being edited. */
  form?: "new" | "edit";
  /** `form=new` only: the role id to start from (a duplicate). */
  from?: string;
}

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateRolesSearch(
  search: Record<string, unknown>,
): RolesSearch {
  const form =
    search.form === "new" || search.form === "edit" ? search.form : undefined;
  return {
    role: text(search.role),
    q: text(search.q),
    form,
    from: form === "new" ? text(search.from) : undefined,
  };
}
