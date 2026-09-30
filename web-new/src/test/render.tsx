import type { ReactElement } from "react";
import {
  render,
  type RenderOptions,
  type RenderResult,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { configureAxe } from "jest-axe";

import { AppProviders } from "@/lib/app-providers";

/**
 * axe with the jsdom-incompatible rules off. jsdom has no layout or computed color,
 * so `color-contrast` (and region/landmark rules that need a full page) are proved
 * elsewhere: the contrast script and Playwright with @axe-core/playwright.
 */
export const axe = configureAxe({
  rules: {
    "color-contrast": { enabled: false },
    region: { enabled: false },
  },
});

export type RenderWithProvidersOptions = Omit<RenderOptions, "wrapper"> & {
  /** Skip the shared providers (TooltipProvider, LiveRegionProvider, OverlayStack) when a test needs none. */
  providers?: boolean;
  /** Mount the app-level ToastProvider (off by default: its empty list and region would show up in other components' queries). */
  toast?: boolean;
  /** Written as `data-theme` / `data-density` on a wrapper element (CSS cascade only, CC-32). */
  theme?: "light" | "dark";
  density?: "comfortable" | "compact";
};

/**
 * render() plus the shared providers that exist so far, plus a ready `user` (user-event v14):
 *
 *   const { user } = renderWithProviders(<Kbd shortcut="search.focus" />);
 *   await user.tab();
 *   expect(await axe(container)).toHaveNoViolations();
 */
export function renderWithProviders(
  ui: ReactElement,
  {
    providers = true,
    toast = false,
    theme,
    density,
    ...options
  }: RenderWithProvidersOptions = {},
): RenderResult & { user: ReturnType<typeof userEvent.setup> } {
  const user = userEvent.setup();
  const result = render(ui, {
    ...options,
    wrapper: ({ children }) => {
      const inner = providers ? (
        <AppProviders toast={toast}>{children}</AppProviders>
      ) : (
        <>{children}</>
      );
      return theme || density ? (
        <div data-theme={theme} data-density={density}>
          {inner}
        </div>
      ) : (
        inner
      );
    },
  });
  return { ...result, user };
}
