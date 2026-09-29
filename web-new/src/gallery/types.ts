import type { ReactNode } from "react";

export type Theme = "light" | "dark";
export type Density = "comfortable" | "compact";
export type Pointer = "fine" | "coarse";
export type Interaction = "hover" | "focus" | "focus-visible" | "active";

/**
 * The state renders the REAL component honestly and the specimen is wrong (it contradicts the contract, a rule or
 * another component). The visual case passes when the diff is at most `pixels` (a hard ceiling, set from the measured
 * diff), the reason is printed and written into the case json, and `visual:debt` lists it. Set the ceiling from a
 * measurement, never above it. A state with this marker cannot also mask anything but glyph interiors (`svg.lucide`).
 */
export type KnownSpecDefect = {
  pixels: number;
  /** Tighter ceiling for a theme whose measured diff is much smaller than the other's. `pixels` stays the maximum. */
  pixelsByTheme?: Partial<Record<Theme, number>>;
  /** Tighter ceiling per stage width (a width where the specimen is right needs none: 0). Wins over `pixelsByTheme`. */
  pixelsByWidth?: Record<number, number>;
  /** Ceiling per theme and width, for a comparison whose measurement varies on both axes. Wins over the other two. */
  pixelsByCase?: Partial<Record<Theme, Record<number, number>>>;
  /**
   * The specimen box has another size than the real component. Both images are padded to the larger size with a marker
   * colour before the diff, so the extra area counts as differing pixels and stays bounded by the ceiling.
   */
  allowSizeMismatch?: boolean;
  reason: string;
  /** The specimen selector at fault, when there is one. */
  specSelector?: string;
};

/** One renderable state of a component: the unit of the gallery and of every visual test. */
export type StateDef = {
  /** Stable, kebab-case; used in reference file names and URLs. */
  id: string;
  /** MUST equal the specimen's `.lbl` text for this state exactly (it is the join key to the specimen). */
  label: string;
  render: () => ReactNode;
  /**
   * `false` for a state with no specimen `.state` cell to diff against (no reference capture, no visual case).
   * It stays in the gallery and is reachable from browser cases through `openState`.
   */
  visual?: false;
  /**
   * Applied by Playwright to the element matching `[data-visual-target]` before the screenshot.
   * The specimen forces these with classes, so the reference is already in that state.
   */
  interaction?: Interaction;
  /** Container (stage) widths in px this state is checked at. Default: DEFAULT_WIDTHS. */
  widths?: number[];
  /** Default: both. */
  themes?: Theme[];
  /** Default: fine. `coarse` runs in a touch context (hasTouch) so `pointer: coarse` matches. */
  pointer?: Pointer;
  /** Default: comfortable. */
  density?: Density;
  /**
   * CSS selectors whose boxes are blanked in BOTH images before the diff. Only for pixels that differ
   * by design (for example lucide glyphs against the specimen's stand-in sprite). Add a comment saying
   * why; the raw unmasked diff is still reported.
   */
  mask?: string[];
  /**
   * axe rules to skip for this state only, with a comment saying why. Typical: `color-contrast` on a
   * deliberately disabled control (G-17 exempts it) drawn as a plain element.
   */
  axeDisable?: string[];
  /** See `KnownSpecDefect`. Pixels only: no masks beyond glyph interiors. */
  knownSpecDefect?: KnownSpecDefect;
};

export type StatesModule = { states: StateDef[] };

/** Widths for a state that does not declare its own. Responsive components list 360, 840 and 1280. */
export const DEFAULT_WIDTHS = [840];
export const DEFAULT_THEMES: Theme[] = ["light", "dark"];
export const DEFAULT_DENSITY: Density = "comfortable";
export const DEFAULT_POINTER: Pointer = "fine";

/** Identity helper so a states file is type-checked: `export const states = defineStates([...])`. */
export function defineStates(states: StateDef[]): StateDef[] {
  return states;
}
