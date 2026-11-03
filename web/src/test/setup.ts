import "@testing-library/jest-dom/vitest";
import { afterEach, expect, vi } from "vitest";
import { cleanup, configure } from "@testing-library/react";
import { toHaveNoViolations } from "jest-axe";

import { toast } from "@/components/toast";

// jest-axe's matcher, registered once for every test file: expect(await axe(el)).toHaveNoViolations().
expect.extend(toHaveNoViolations);

// findBy*/waitFor give up after 1 s by default; a two-core CI runner under the
// whole suite needs longer for a dialog or a chip to appear. A passing wait
// still returns as soon as its condition holds.
configure({ asyncUtilTimeout: 4000 });

afterEach(() => {
  cleanup();
  // The default toast store outlives a test: an earlier test's toasts would fill the visible slots. Cleared only
  // after the unmount, or the still-mounted region re-renders outside act and React warns.
  toast.clear();
});

// jsdom has no layout. Components that observe size get inert stubs (CC-48);
// layout behavior is proved in Playwright, not here.
class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
class IntersectionObserverStub {
  readonly root = null;
  readonly rootMargin = "";
  readonly thresholds: readonly number[] = [];
  observe() {}
  unobserve() {}
  disconnect() {}
  takeRecords() {
    return [];
  }
}
vi.stubGlobal("ResizeObserver", ResizeObserverStub);
vi.stubGlobal("IntersectionObserver", IntersectionObserverStub);

// matchMedia is missing in jsdom; default to "no match" (fine pointer, no reduced motion).
if (typeof window.matchMedia !== "function") {
  window.matchMedia = (query: string): MediaQueryList => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  });
}

// scrollIntoView / pointer capture are absent in jsdom and used by Radix.
Element.prototype.scrollIntoView ??= () => {};
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.releasePointerCapture ??= () => {};
