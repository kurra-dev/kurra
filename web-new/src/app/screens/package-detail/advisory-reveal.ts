/** More advisories than this are paged, so a package with hundreds does not make the pane endlessly tall. */
export const ADVISORIES_PER_PAGE = 5;

export const REVEAL_EVENT = "kurra:reveal-advisory";

/** Shows the page that holds the advisory and scrolls to it (a link elsewhere in the pane cannot know which page that is). */
export function revealAdvisory(id: string) {
  window.dispatchEvent(new CustomEvent(REVEAL_EVENT, { detail: id }));
}
