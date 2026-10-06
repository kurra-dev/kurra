import { text } from "../registry-common/list-state";

/** The URL's params. Overlays and the detail are search state on one path: a pathname change closes every overlay. */
export interface ServicePrincipalsSearch {
  /** The Create service principal dialog is open. */
  create?: true;
  /** The principal being edited (an id): the Edit dialog. */
  edit?: string;
  /** The principal shown in detail (an id), in place of the list. */
  principal?: string;
  /** With `principal`: the create token page in place of the detail. */
  form?: "token";
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateServicePrincipalsSearch(
  search: Record<string, unknown>,
): ServicePrincipalsSearch {
  const create =
    search.create === true || search.create === "1" || search.create === 1;
  const principal = text(search.principal);
  return {
    ...(create ? { create: true as const } : {}),
    ...(text(search.edit) ? { edit: text(search.edit) } : {}),
    ...(principal ? { principal } : {}),
    ...(principal && search.form === "token" ? { form: "token" as const } : {}),
  };
}
