import { SEARCH_ID, searchHref } from "./nav";

/**
 * Where `/` (and `g s`) end up when the page has no search field of its own (the shell then calls onNavigate with
 * the Search href): another page goes to Search; Search itself has no field to focus, so the top-bar Search control
 * takes focus (it is the palette's field-style trigger).
 */
export function routeSearchKey(
  href: string,
  currentId: string | null,
  navigate: (href: string) => void,
  root: ParentNode = document,
): void {
  if (href === searchHref && currentId === SEARCH_ID) {
    root
      .querySelector<HTMLElement>('[data-shell-part="search-trigger"]')
      ?.focus();
    return;
  }
  navigate(href);
}
