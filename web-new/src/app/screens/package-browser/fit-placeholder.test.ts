import { afterEach, describe, expect, it, vi } from "vitest";

import { pickPlaceholder } from "./fit-placeholder";

const LONG = "Search packages, or filter with ecosystem:npm";
const SHORT = "Search packages";

function input(width: number) {
  const el = document.createElement("input");
  document.body.append(el);
  Object.defineProperty(el, "clientWidth", { value: width });
  return el;
}

function fakeCanvas(pxPerChar: number) {
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    () =>
      ({
        font: "",
        measureText: (t: string) => ({ width: t.length * pxPerChar }),
      }) as unknown as CanvasRenderingContext2D,
  );
}

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("pickPlaceholder", () => {
  it("keeps the long hint when it fits", () => {
    fakeCanvas(8);
    expect(pickPlaceholder(input(600), [LONG, SHORT])).toBe(LONG);
  });

  it("falls back to the short one when the long would clip (narrow field)", () => {
    fakeCanvas(8);
    expect(pickPlaceholder(input(200), [LONG, SHORT])).toBe(SHORT);
  });

  it("uses the last candidate as the floor and the first when unmeasurable", () => {
    fakeCanvas(8);
    expect(pickPlaceholder(input(20), [LONG, SHORT])).toBe(SHORT);
    expect(pickPlaceholder(input(0), [LONG, SHORT])).toBe(LONG);
  });
});
