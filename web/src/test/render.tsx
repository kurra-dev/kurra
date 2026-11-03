import type { ReactElement } from "react";
import {
  act,
  cleanup,
  render,
  type RenderOptions,
  type RenderResult,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { configureAxe } from "jest-axe";
import { afterEach } from "vitest";

import { toast } from "@/components/toast";
import { AppProviders } from "@/lib/app-providers";

// The default toast store outlives a test: an earlier test's toasts would fill the visible slots. Cleared here, after
// the unmount, rather than in a test file's own afterEach, which Vitest runs before the shared setup's cleanup while
// the region is still mounted (React then warns about an update outside act). Here and not in setup.ts: loading the
// toast module installs the message compiler, which the i18n tests must see uninstalled; this file already loads it.
afterEach(() => {
  cleanup();
  toast.clear();
});

/**
 * axe with the jsdom-incompatible rules off. jsdom has no layout or computed color,
 * so `color-contrast` (and region/landmark rules that need a full page) are proved
 * elsewhere: the contrast script and Playwright with @axe-core/playwright.
 * Inside act: a run takes long enough for pending data and timers to land, and
 * their updates would otherwise draw React's act warning.
 */
const configuredAxe = configureAxe({
  rules: {
    "color-contrast": { enabled: false },
    region: { enabled: false },
  },
});
export const axe: typeof configuredAxe = async (...args) => {
  let results: Awaited<ReturnType<typeof configuredAxe>> | undefined;
  await act(async () => {
    results = await configuredAxe(...args);
  });
  return results!;
};

export type RenderWithProvidersOptions = Omit<RenderOptions, "wrapper"> & {
  /** Skip the shared providers (TooltipProvider, LiveRegionProvider, OverlayStack) when a test needs none. */
  providers?: boolean;
  /** Mount the app-level ToastProvider (off by default: its empty list and region would show up in other components' queries). */
  toast?: boolean;
  /** Locale the tree renders in; defaults to the source locale, ignoring storage and the browser's languages. */
  locale?: string;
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
    locale,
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
        <AppProviders toast={toast} locale={locale}>
          {children}
        </AppProviders>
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
