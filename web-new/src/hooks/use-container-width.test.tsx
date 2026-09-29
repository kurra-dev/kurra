import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { mockResizeObserver } from "@/test/resize-observer";

import { useContainerWidth } from "./use-container-width";

let ro: ReturnType<typeof mockResizeObserver>;
const realGetComputedStyle = window.getComputedStyle.bind(window);

// jsdom does not implement container-name / container-type: report them from data attributes.
beforeEach(() => {
  ro = mockResizeObserver();
  vi.spyOn(window, "getComputedStyle").mockImplementation((el: Element) => {
    const base = realGetComputedStyle(el);
    return new Proxy(base, {
      get(target, prop) {
        if (prop === "containerName")
          return el.getAttribute("data-cname") ?? "";
        if (prop === "containerType")
          return el.hasAttribute("data-cname") ? "inline-size" : "normal";
        const v = Reflect.get(target, prop);
        return typeof v === "function" ? v.bind(target) : v;
      },
    });
  });
});
afterEach(() => {
  ro.restore();
  vi.restoreAllMocks();
});

function Probe({ name }: { name: string }) {
  const { ref, width } = useContainerWidth(name);
  return (
    <span ref={ref} data-testid-free="probe">
      {width === null ? "none" : String(width)}
    </span>
  );
}

describe("useContainerWidth (CC-33, CC-58)", () => {
  it("is null with no named container above", () => {
    render(<Probe name="vp" />);
    expect(screen.getByText("none")).toBeInTheDocument();
  });

  it("reports the content width of the nearest container with that name and follows resizes", () => {
    const { container } = render(
      <div data-cname="vp">
        <div data-cname="x-toolbar">
          <Probe name="vp" />
        </div>
      </div>,
    );
    const vp = container.querySelector('[data-cname="vp"]');
    expect(vp).not.toBeNull();
    ro.fire(vp as Element, { width: 512 });
    expect(screen.getByText("512")).toBeInTheDocument();
    ro.fire(vp as Element, { width: 479 });
    expect(screen.getByText("479")).toBeInTheDocument();
  });

  it("finds a different name independently", () => {
    const { container } = render(
      <div data-cname="vp">
        <div data-cname="x-toolbar">
          <Probe name="x-toolbar" />
        </div>
      </div>,
    );
    ro.fire(container.querySelector('[data-cname="x-toolbar"]') as Element, {
      width: 300,
    });
    expect(screen.getByText("300")).toBeInTheDocument();
  });

  it("seeds with the content box (border box less padding and border), not the border box", () => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
      function (this: Element) {
        return this.hasAttribute("data-cname")
          ? ({ width: 360 } as DOMRect)
          : ({ width: 0 } as DOMRect);
      },
    );
    render(
      <div data-cname="vp" style={{ padding: "0 16px", border: "1px solid" }}>
        <Probe name="vp" />
      </div>,
    );
    expect(screen.getByText("326")).toBeInTheDocument();
  });
});
