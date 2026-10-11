import { afterEach, describe, expect, it } from "vitest";
import { render } from "@testing-library/react";

import { mockResizeObserver } from "@/test/resize-observer";

import { useIsTruncated } from "./use-is-truncated";

function Probe({ scroll, client }: { scroll: number; client: number }) {
  const { ref, truncated } = useIsTruncated<HTMLSpanElement>();
  return (
    <span
      ref={(el) => {
        if (el) {
          Object.defineProperty(el, "scrollWidth", {
            configurable: true,
            value: scroll,
          });
          Object.defineProperty(el, "clientWidth", {
            configurable: true,
            value: client,
          });
        }
        ref(el);
      }}
      data-truncated={truncated ? "" : undefined}
    >
      text
    </span>
  );
}

let ro: ReturnType<typeof mockResizeObserver>;
afterEach(() => ro?.restore());

describe("useIsTruncated (G-41)", () => {
  it("is false when content fits", () => {
    const { container } = render(<Probe scroll={100} client={100} />);
    expect(container.querySelector("[data-truncated]")).toBeNull();
  });

  it("is true when content overflows", () => {
    const { container } = render(<Probe scroll={180} client={100} />);
    expect(container.querySelector("[data-truncated]")).not.toBeNull();
  });

  it("re-measures on resize", () => {
    ro = mockResizeObserver();
    const { container, rerender } = render(<Probe scroll={100} client={100} />);
    expect(container.querySelector("[data-truncated]")).toBeNull();
    rerender(<Probe scroll={100} client={60} />);
    expect(container.querySelector("[data-truncated]")).not.toBeNull();
  });
});
