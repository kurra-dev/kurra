import "@testing-library/jest-dom/vitest";
import { afterEach, expect, vi } from "vitest";
import { cleanup, configure } from "@testing-library/react";
import { toHaveNoViolations } from "jest-axe";

// jest-axe's matcher, registered once for every test file: expect(await axe(el)).toHaveNoViolations().
expect.extend(toHaveNoViolations);

// jest-axe only types its matcher on the jest namespace, which Vitest no longer reads.
declare module "vitest" {
  interface Matchers<R extends void | Promise<void>> {
    toHaveNoViolations(): R;
  }
}

// findBy*/waitFor give up after 1 s by default; a two-core CI runner under the
// whole suite needs longer for a dialog or a chip to appear. A passing wait
// still returns as soon as its condition holds.
configure({ asyncUtilTimeout: 4000 });

afterEach(() => {
  cleanup();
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

// jsdom resolves display per element but loads no stylesheet, so every element is inline and an accessible name runs
// its parts together ("Members24"). Give the display utilities their meaning: a flex or grid item and an absolutely
// positioned (sr-only) element are blockified in a browser, and a block-level part adds a word break to the name.
const display = document.createElement("style");
display.textContent = `
  .flex > *, .inline-flex > *, .grid > *, .inline-grid > * { display: block; }
  .block { display: block; }
  .inline-block { display: inline-block; }
  .flex { display: flex; }
  .inline-flex { display: inline-flex; }
  .grid { display: grid; }
  .inline-grid { display: inline-grid; }
  .sr-only { display: block; }
`;
document.head.appendChild(display);

// scrollIntoView / pointer capture are absent in jsdom and used by Radix.
Element.prototype.scrollIntoView ??= () => {};
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.releasePointerCapture ??= () => {};
