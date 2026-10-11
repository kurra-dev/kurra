import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";

import { useState } from "react";

import { SHEET_UNDER_PX, usePresentation } from "./use-presentation";

let media: ReturnType<typeof mockMatchMedia>;
let ro: ReturnType<typeof mockResizeObserver>;
const realGetComputedStyle = window.getComputedStyle.bind(window);

beforeEach(() => {
  media = mockMatchMedia();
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
  media.restore();
  ro.restore();
  vi.restoreAllMocks();
});

function Probe() {
  const [anchor, setAnchor] = useState<Element | null>(null);
  return (
    <button ref={setAnchor} type="button">
      {usePresentation(anchor)}
    </button>
  );
}

const withVp = () =>
  render(
    <div data-cname="vp">
      <Probe />
    </div>,
  );

describe("usePresentation (R-01)", () => {
  it("is popper on a fine pointer with no container", () => {
    render(<Probe />);
    expect(screen.getByRole("button")).toHaveTextContent("popper");
  });

  it("is sheet on a coarse pointer", () => {
    media.set("(pointer: coarse)", true);
    render(<Probe />);
    expect(screen.getByRole("button")).toHaveTextContent("sheet");
  });

  it("is sheet when the vp container is under 480 and popper at 480", () => {
    expect(SHEET_UNDER_PX).toBe(480);
    const { container } = withVp();
    const vp = container.querySelector('[data-cname="vp"]') as Element;
    ro.fire(vp, { width: 479 });
    expect(screen.getByRole("button")).toHaveTextContent("sheet");
    ro.fire(vp, { width: 480 });
    expect(screen.getByRole("button")).toHaveTextContent("popper");
  });

  it("reads the outermost vp: a narrow nested vp (drawer body) does not make a sheet", () => {
    const { container } = render(
      <div data-cname="vp" data-testid="page">
        <div data-cname="vp" data-testid="panel">
          <Probe />
        </div>
      </div>,
    );
    const page = container.querySelector('[data-testid="page"]') as Element;
    const panel = container.querySelector('[data-testid="panel"]') as Element;
    ro.fire(page, { width: 1440 });
    ro.fire(panel, { width: 360 });
    expect(screen.getByRole("button")).toHaveTextContent("popper");
    ro.fire(page, { width: 400 });
    expect(screen.getByRole("button")).toHaveTextContent("sheet");
  });
});
