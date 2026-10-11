import { createRef } from "react";
import { describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";

import { mergeRefs, useMergedRef } from "./use-merged-ref";

function Probe({
  a,
  b,
}: {
  a: React.Ref<HTMLDivElement>;
  b: React.Ref<HTMLDivElement>;
}) {
  const ref = useMergedRef(a, b);
  return <div ref={ref} />;
}

describe("useMergedRef (CC-12)", () => {
  it("sets object and callback refs, and clears them on unmount", () => {
    const obj = createRef<HTMLDivElement>();
    const fn = vi.fn();
    const { container, unmount } = render(<Probe a={obj} b={fn} />);
    expect(obj.current).toBe(container.firstChild);
    expect(fn).toHaveBeenCalledWith(container.firstChild);
    unmount();
    expect(obj.current).toBeNull();
  });

  it("uses a callback ref's cleanup function when it returns one", () => {
    const cleanup = vi.fn();
    const ref = mergeRefs<HTMLDivElement>(() => cleanup);
    const el = document.createElement("div");
    const done = ref(el);
    expect(typeof done).toBe("function");
    (done as () => void)();
    expect(cleanup).toHaveBeenCalledTimes(1);
  });

  it("ignores undefined and null refs", () => {
    const { container } = render(<Probe a={null} b={undefined as never} />);
    expect(container.firstChild).not.toBeNull();
  });
});
