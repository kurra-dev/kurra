import type { AnchoredSide } from "./anchored-overlay.types";

export type PlacementTokens = {
  offset: number;
  margin: number;
  flipMin: number;
  minH: number;
};

export const DEFAULT_TOKENS: PlacementTokens = {
  offset: 4,
  margin: 8,
  flipMin: 200,
  minH: 120,
};

function px(value: string, fallback: number): number {
  const n = parseFloat(value);
  return Number.isFinite(n) ? n : fallback;
}

/** Read once per open, never a literal (ANO-02, CC-64). */
export function readPlacementTokens(
  root: Element = document.documentElement,
): PlacementTokens {
  const cs = getComputedStyle(root);
  const get = (name: string, fallback: number) =>
    px(cs.getPropertyValue(name), fallback);
  return {
    offset: get("--overlay-offset", DEFAULT_TOKENS.offset),
    margin: get("--overlay-margin", DEFAULT_TOKENS.margin),
    flipMin: get("--overlay-flip-min", DEFAULT_TOKENS.flipMin),
    minH: get("--overlay-min-h", DEFAULT_TOKENS.minH),
  };
}

export type SideInput = {
  /** Space between the trigger's bottom edge (less the offset) and the viewport bottom. */
  below: number;
  /** Space between the viewport top and the trigger's top edge (less the offset). */
  above: number;
  /** Natural (uncapped) surface height, null when not measured yet. */
  natural: number | null;
  flipMin: number;
};

/** ANO-03: flip when below is under the threshold and above is larger. */
export function chooseSide(
  { below, above, natural, flipMin }: SideInput,
  preferred: AnchoredSide = "bottom",
): AnchoredSide {
  const threshold = natural !== null && natural < flipMin ? natural : flipMin;
  if (preferred === "top")
    return above < threshold && below > above ? "bottom" : "top";
  return below < threshold && above > below ? "top" : "bottom";
}

/** ANO-05: space on the chosen side less the margin, never under the floor. */
export function capHeight(space: number, margin: number, floor: number) {
  return Math.max(floor, Math.floor(space - margin));
}

export type Placement = {
  side: AnchoredSide;
  maxHeight: number;
  /** Neither side offers the floor: the surface may cover its trigger. */
  coversTrigger: boolean;
};

export function resolvePlacement(
  input: SideInput,
  tokens: Pick<PlacementTokens, "margin" | "minH">,
  preferred: AnchoredSide = "bottom",
): Placement {
  const side = chooseSide(input, preferred);
  const space = side === "top" ? input.above : input.below;
  const coversTrigger =
    Math.max(input.above, input.below) - tokens.margin < tokens.minH;
  return {
    side,
    maxHeight: capHeight(space, tokens.margin, tokens.minH),
    coversTrigger,
  };
}

/** ANO-06: the surface never exceeds the viewport width less two margins. */
export const maxSurfaceWidth = (viewportWidth: number, margin: number) =>
  Math.max(0, viewportWidth - 2 * margin);

const zero = (r: DOMRect) => r.width === 0 && r.height === 0;

/** Boxes that clip `el`: overflow ancestors on its containing-block chain (a fixed element escapes them). */
function clipBoxes(el: Element): DOMRect[] {
  const boxes: DOMRect[] = [];
  let position = getComputedStyle(el).position;
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (/^fixed$/.test(position)) break;
    const cs = getComputedStyle(p);
    if (position === "absolute" && cs.position === "static") continue;
    if (/(auto|scroll|hidden|clip)/.test(`${cs.overflowX}${cs.overflowY}`)) {
      boxes.push(p.getBoundingClientRect());
    }
    position = cs.position;
  }
  return boxes;
}

/** ANO-19: removed, hidden, zero-size, or fully scrolled out of a clipping ancestor. */
export function isTriggerDetached(el: Element): boolean {
  if (!el.isConnected) return true;
  for (let p: Element | null = el; p; p = p.parentElement) {
    if (getComputedStyle(p).display === "none") return true;
  }
  const rect = el.getBoundingClientRect();
  const layout = !zero(document.documentElement.getBoundingClientRect());
  if (!layout) return false;
  if (zero(rect)) return true;
  return clipBoxes(el).some(
    (b) =>
      !zero(b) &&
      (rect.bottom <= b.top ||
        rect.top >= b.bottom ||
        rect.right <= b.left ||
        rect.left >= b.right),
  );
}

/** Natural height of a surface: its children's full heights plus padding and border. */
export function naturalHeightOf(surface: HTMLElement): number {
  const cs = getComputedStyle(surface);
  const chrome =
    (parseFloat(cs.paddingTop) || 0) +
    (parseFloat(cs.paddingBottom) || 0) +
    (parseFloat(cs.borderTopWidth) || 0) +
    (parseFloat(cs.borderBottomWidth) || 0);
  let sum = 0;
  for (const child of Array.from(surface.children)) {
    if (child instanceof HTMLElement) {
      sum += Math.max(child.scrollHeight, child.offsetHeight);
    }
  }
  return sum + chrome;
}
