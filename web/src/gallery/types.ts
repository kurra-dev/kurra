import type { ReactNode } from "react";

export type Theme = "light" | "dark";
export type Density = "comfortable" | "compact";
export type Pointer = "fine" | "coarse";
export type Interaction = "hover" | "focus" | "focus-visible" | "active";

/** One renderable state of a component: the unit of the gallery and of every visual test. */
export type StateDef = {
  /** Stable, kebab-case; used in URLs. */
  id: string;
  /** Shown in the gallery index and, with `lbl=1`, in the harness cell. */
  label: string;
  render: () => ReactNode;
  /**
   * `false` keeps the state out of the visual suite. It stays in the gallery and is reachable from browser
   * cases through `openState`.
   */
  visual?: false;
  /** Applied by Playwright to the element matching `[data-visual-target]` before the axe scan. */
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
   * axe rules to skip for this state only, with a comment saying why. Typical: `color-contrast` on a
   * deliberately disabled control (G-17 exempts it) drawn as a plain element.
   */
  axeDisable?: string[];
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
