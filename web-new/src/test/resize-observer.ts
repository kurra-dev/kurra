import { act } from "@testing-library/react";
import { vi } from "vitest";

type Callback = ResizeObserverCallback;

/**
 * Controllable ResizeObserver: `fire(el, { width })` delivers an entry (content-box width)
 * to every observer watching `el`. Returns a restore function via `restore()`.
 */
export function mockResizeObserver() {
  const observers = new Set<{ cb: Callback; targets: Set<Element> }>();

  class MockRO {
    private rec: { cb: Callback; targets: Set<Element> };
    constructor(cb: Callback) {
      this.rec = { cb, targets: new Set() };
      observers.add(this.rec);
    }
    observe(el: Element) {
      this.rec.targets.add(el);
    }
    unobserve(el: Element) {
      this.rec.targets.delete(el);
    }
    disconnect() {
      this.rec.targets.clear();
      observers.delete(this.rec);
    }
  }
  vi.stubGlobal("ResizeObserver", MockRO);

  return {
    fire(el: Element, { width }: { width: number }) {
      const entry = {
        target: el,
        contentRect: { width, height: 0 },
        contentBoxSize: [{ inlineSize: width, blockSize: 0 }],
      } as unknown as ResizeObserverEntry;
      act(() => {
        observers.forEach((o) => {
          if (o.targets.has(el)) o.cb([entry], o as unknown as ResizeObserver);
        });
      });
    },
    restore() {
      vi.unstubAllGlobals();
    },
  };
}
