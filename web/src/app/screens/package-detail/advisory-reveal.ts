/** More advisories than this are paged, so a package with hundreds does not make the pane endlessly tall. */
export const ADVISORIES_PER_PAGE = 5;

export const REVEAL_EVENT = "kurra:reveal-advisory";

export const LAYER_EVENT = "kurra:show-layer-advisories";

/** An image layer, by its digest and the step of the Layers table that made it. */
export interface LayerFilter {
  digest: string;
  step: number;
}

/** Shows only the advisories that affect a package in the layer, and scrolls to the Advisories panel. */
export function showLayerAdvisories(layer: LayerFilter) {
  window.dispatchEvent(new CustomEvent(LAYER_EVENT, { detail: layer }));
  document
    .getElementById("advisories-panel")
    ?.scrollIntoView({ block: "start" });
}

/** Shows the page that holds the advisory and scrolls to it (a link elsewhere in the pane cannot know which page that is). */
export function revealAdvisory(id: string) {
  window.dispatchEvent(new CustomEvent(REVEAL_EVENT, { detail: id }));
}
