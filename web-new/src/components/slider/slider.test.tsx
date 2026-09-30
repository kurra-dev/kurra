import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, createEvent, fireEvent, screen } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { Slider, sliderMessages, sliderVariants } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  // jsdom has no pointer capture.
  Element.prototype.setPointerCapture = () => {};
  Element.prototype.releasePointerCapture = () => {};
  Element.prototype.hasPointerCapture = () => true;
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const px = (v: number) => `${v} px`;
const pixels = (v: number) => `${v} pixels`;

type BasicProps = Omit<
  Partial<React.ComponentProps<typeof Slider>>,
  "aria-label" | "aria-labelledby"
> & { "aria-label"?: string };

function Basic(props: BasicProps) {
  return (
    <Slider
      aria-label="Text size"
      min={12}
      max={20}
      defaultValue={14}
      formatValue={px}
      formatAriaValueText={pixels}
      {...props}
    />
  );
}

// jsdom has no PointerEvent: give the event its coordinates by hand.
function pointer(
  type: "pointerDown" | "pointerMove" | "pointerUp",
  el: Element,
  clientX: number,
) {
  const ev = createEvent[type](el, { pointerId: 1, button: 0 });
  Object.defineProperties(ev, {
    clientX: { value: clientX },
    clientY: { value: 12 },
    pointerId: { value: 1 },
    button: { value: 0 },
  });
  fireEvent(el, ev);
}

const thumb = () => screen.getByRole("slider", { name: "Text size" });

// Pointer geometry for jsdom: a 100px wide control at x=0.
function stubGeometry() {
  const control = document.querySelector<HTMLElement>(
    '[data-slot="slider-control"]',
  )!;
  control.getBoundingClientRect = () =>
    ({
      left: 0,
      right: 100,
      width: 100,
      top: 0,
      bottom: 24,
      height: 24,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    }) as DOMRect;
  control.setPointerCapture = () => {};
  control.releasePointerCapture = () => {};
  control.hasPointerCapture = () => true;
  return control;
}

describe("slider", () => {
  it("V1 CC-12 [unit] ref reaches the root, thumbRef the thumb", () => {
    const ref = createRef<HTMLSpanElement>();
    const thumbRef = createRef<HTMLSpanElement>();
    renderWithProviders(<Basic ref={ref} thumbRef={thumbRef} />);
    expect(ref.current).toBe(
      document.querySelector('[data-slot="slider"]') as HTMLElement,
    );
    expect(thumbRef.current).toBe(thumb());
  });

  it("V2 CC-13 CC-14 [unit] className is last, style merges", () => {
    renderWithProviders(
      <Basic className="custom-class" style={{ color: "red" }} />,
    );
    const root = document.querySelector<HTMLElement>('[data-slot="slider"]')!;
    const classes = root.className.split(" ");
    expect(classes[classes.length - 1]).toBe("custom-class");
    expect(root.style.color).toBe("red");
    expect(sliderVariants()).toContain("max-w-80");
    expect(sliderMessages).toEqual({});
  });

  it("V3 CC-20 [unit] data-variant mirrors the prop", () => {
    const { rerender } = renderWithProviders(<Basic variant="stepped" />);
    const root = document.querySelector('[data-slot="slider"]')!;
    expect(root).toHaveAttribute("data-variant", "stepped");
    expect(root).toHaveAttribute("data-orientation", "horizontal");
    rerender(<Basic />);
    expect(root).toHaveAttribute("data-variant", "continuous");
  });

  it("V3 CC-22 [unit] controlled and uncontrolled behave the same", async () => {
    const un = vi.fn();
    const co = vi.fn();
    function Controlled() {
      const [v, setV] = useState(14);
      return (
        <Basic
          aria-label="Controlled"
          value={v}
          onValueChange={(n) => {
            co(n);
            setV(n);
          }}
        />
      );
    }
    const { user } = renderWithProviders(
      <>
        <Basic onValueChange={un} />
        <Controlled />
      </>,
    );
    const t1 = screen.getByRole("slider", { name: "Text size" });
    const t2 = screen.getByRole("slider", { name: "Controlled" });
    await user.tab();
    await user.keyboard("{ArrowRight}{ArrowRight}");
    await user.tab();
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(un.mock.calls).toEqual([[15], [16]]);
    expect(co.mock.calls).toEqual(un.mock.calls);
    expect(t1).toHaveAttribute("aria-valuenow", "16");
    expect(t2).toHaveAttribute("aria-valuenow", "16");
  });

  it("V3 CC-22 [unit] a controlled value that the parent refuses stays put", async () => {
    const { user } = renderWithProviders(<Basic value={14} />);
    await user.click(thumb());
    await user.keyboard("{ArrowRight}");
    expect(thumb()).toHaveAttribute("aria-valuenow", "14");
  });

  it("V4 SLD-03 [unit] warns for 2 and 102 positions", () => {
    const { unmount } = renderWithProviders(<Basic min={0} max={1} />);
    expect(warned("2 positions")).toBe(true);
    unmount();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(<Basic min={0} max={101} />);
    expect(warned("102 positions")).toBe(true);
  });

  it("V4 SLD-03 [unit] no warning for 3 and 101 positions; value is a number, not an array", () => {
    const { unmount } = renderWithProviders(<Basic min={0} max={2} />);
    unmount();
    renderWithProviders(<Basic min={0} max={100} />);
    expect(warned("positions")).toBe(false);
    // Type-only: a range is not accepted.
    const typeOnly = () => (
      // @ts-expect-error value must be a number
      <Basic value={[1, 2]} />
    );
    void typeOnly;
  });

  it("V5 SLD-02 [unit] value text with unit and end labels are always rendered", () => {
    renderWithProviders(<Basic />);
    expect(
      document.querySelector('[data-slot="slider-value"]'),
    ).toHaveTextContent("14 px");
    expect(
      document.querySelector('[data-slot="slider-min"]'),
    ).toHaveTextContent("12 px");
    expect(
      document.querySelector('[data-slot="slider-max"]'),
    ).toHaveTextContent("20 px");
    expect(
      document.querySelector('[data-slot="slider-value"]'),
    ).toHaveAttribute("aria-hidden", "true");
  });

  it("V6 CC-27 [unit][keyboard] unavailable: focusable, aria-disabled, keys and pointer do not change the value, reason on focus", async () => {
    const onChange = vi.fn();
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        unavailable={{ reason: "Set by your Organization" }}
        onValueChange={onChange}
        onValueCommit={onCommit}
      />,
    );
    await user.tab();
    expect(thumb()).toHaveFocus();
    expect(thumb()).toHaveAttribute("aria-disabled", "true");
    expect(thumb()).toHaveAttribute("data-unavailable");
    await user.keyboard("{ArrowRight}{End}{PageUp}");
    stubGeometry();
    pointer(
      "pointerDown",
      document.querySelector('[data-slot="slider-control"]')!,
      90,
    );
    expect(thumb()).toHaveAttribute("aria-valuenow", "14");
    expect(onChange).not.toHaveBeenCalled();
    expect(onCommit).not.toHaveBeenCalled();
    expect(document.querySelector('[data-slot="slider"]')).not.toHaveAttribute(
      "data-dragging",
    );
    expect(
      await screen.findAllByText("Set by your Organization"),
    ).not.toHaveLength(0);
  });

  it("V6 CC-27 [unit] disabled is not focusable and carries data-disabled", async () => {
    const { user } = renderWithProviders(<Basic disabled />);
    await user.tab();
    expect(thumb()).not.toHaveFocus();
    expect(thumb()).toHaveAttribute("data-disabled");
    expect(thumb()).toHaveAttribute("aria-disabled", "true");
  });

  it("V7 SLD-04 [keyboard] the thumb has min, max, now and text; keys move by 1 and 10, Home and End", async () => {
    const { user } = renderWithProviders(
      <Basic min={0} max={100} defaultValue={50} />,
    );
    const t = thumb();
    expect(t).toHaveAttribute("aria-valuemin", "0");
    expect(t).toHaveAttribute("aria-valuemax", "100");
    expect(t).toHaveAttribute("aria-valuenow", "50");
    expect(t).toHaveAttribute("aria-valuetext", "50 pixels");
    expect(t).toHaveAttribute("aria-orientation", "horizontal");
    await user.tab();
    expect(t).toHaveFocus();
    const now = () => t.getAttribute("aria-valuenow");
    await user.keyboard("{ArrowRight}");
    expect(now()).toBe("51");
    await user.keyboard("{ArrowUp}");
    expect(now()).toBe("52");
    await user.keyboard("{ArrowLeft}");
    expect(now()).toBe("51");
    await user.keyboard("{ArrowDown}");
    expect(now()).toBe("50");
    await user.keyboard("{PageUp}");
    expect(now()).toBe("60");
    await user.keyboard("{PageDown}");
    expect(now()).toBe("50");
    await user.keyboard("{Home}");
    expect(now()).toBe("0");
    await user.keyboard("{End}");
    expect(now()).toBe("100");
    expect(t).toHaveAttribute("aria-valuetext", "100 pixels");
  });

  it("V7 SLD-04 [axe] aria-valuetext defaults to formatValue", () => {
    renderWithProviders(<Basic formatAriaValueText={undefined} />);
    expect(thumb()).toHaveAttribute("aria-valuetext", "14 px");
  });

  it("V8 SLD-06 [unit] onValueChange while keying, onValueCommit per key", async () => {
    const onChange = vi.fn();
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <Basic onValueChange={onChange} onValueCommit={onCommit} />,
    );
    await user.tab();
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(onChange.mock.calls).toEqual([[15], [16]]);
    expect(onCommit.mock.calls).toEqual([[15], [16]]);
  });

  it("V8 SLD-06 [unit] a drag calls onValueChange live and onValueCommit once on release", () => {
    const onChange = vi.fn();
    const onCommit = vi.fn();
    renderWithProviders(
      <Basic
        min={0}
        max={100}
        defaultValue={0}
        onValueChange={onChange}
        onValueCommit={onCommit}
      />,
    );
    const control = stubGeometry();
    const root = document.querySelector('[data-slot="slider"]')!;
    pointer("pointerDown", control, 20);
    expect(root).toHaveAttribute("data-dragging");
    expect(thumb()).toHaveAttribute("data-dragging");
    pointer("pointerMove", control, 40);
    pointer("pointerMove", control, 60);
    expect(onChange.mock.calls).toEqual([[20], [40], [60]]);
    expect(onCommit).not.toHaveBeenCalled();
    pointer("pointerUp", control, 60);
    act(() => {
      window.dispatchEvent(new Event("pointerup"));
    });
    expect(onCommit.mock.calls).toEqual([[60]]);
    expect(root).not.toHaveAttribute("data-dragging");
  });

  it("V9 SLD-07 [unit] stepped renders ticks for 10 stops or fewer and warns above", () => {
    const { unmount } = renderWithProviders(
      <Basic variant="stepped" min={1} max={7} defaultValue={3} />,
    );
    expect(document.querySelectorAll('[data-slot="slider-tick"]')).toHaveLength(
      7,
    );
    unmount();
    renderWithProviders(
      <Basic variant="stepped" min={0} max={20} defaultValue={3} />,
    );
    expect(document.querySelectorAll('[data-slot="slider-tick"]')).toHaveLength(
      0,
    );
    expect(warned("ticks render for 10 or fewer")).toBe(true);
  });

  it("V9 SLD-07 [unit] continuous never renders ticks", () => {
    renderWithProviders(<Basic min={1} max={7} />);
    expect(document.querySelectorAll('[data-slot="slider-tick"]')).toHaveLength(
      0,
    );
  });

  it("V10 SLD-01 [unit] warns inside a table and a toolbar", () => {
    const { unmount } = renderWithProviders(
      <table>
        <tbody>
          <tr>
            <td>
              <Basic />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warned("table or toolbar")).toBe(true);
    unmount();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <div role="toolbar" aria-label="Tools">
        <Basic />
      </div>,
    );
    expect(warned("table or toolbar")).toBe(true);
  });

  it("V10 SLD-01 [unit] no warning in a plain section", () => {
    renderWithProviders(
      <section>
        <Basic />
      </section>,
    );
    expect(warned("table or toolbar")).toBe(false);
  });

  it("V11 CC-25 [unit] name reaches FormData", () => {
    renderWithProviders(
      <form aria-label="Prefs">
        <Basic name="textSize" defaultValue={16} />
      </form>,
    );
    const form = screen.getByRole("form", { name: "Prefs" }) as HTMLFormElement;
    expect(new FormData(form).get("textSize")).toBe("16");
  });

  it("V12 CC-45 [axe] no violations: default, dragging, unavailable, disabled", async () => {
    const { container } = renderWithProviders(
      <>
        <Basic aria-label="Default" />
        <Basic aria-label="Dragging" min={0} max={100} />
        <Basic
          aria-label="Unavailable"
          unavailable={{ reason: "Managed by policy" }}
        />
        <Basic aria-label="Disabled" disabled />
      </>,
    );
    expect(await axe(container)).toHaveNoViolations();
    const control = document.querySelectorAll<HTMLElement>(
      '[data-slot="slider-control"]',
    )[1]!;
    control.getBoundingClientRect = () =>
      ({
        left: 0,
        right: 100,
        width: 100,
        top: 0,
        bottom: 24,
        height: 24,
      }) as DOMRect;
    pointer("pointerDown", control, 30);
    expect(control.querySelector("[data-dragging]")).not.toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-45 [unit] aria-labelledby names the thumb and no visible label is drawn; native handlers pass through", async () => {
    const onPointerDown = vi.fn();
    renderWithProviders(
      <>
        <span id="lbl">Zoom window</span>
        <Slider
          aria-labelledby="lbl"
          min={1}
          max={7}
          defaultValue={3}
          formatValue={(v) => `${v} d`}
          onPointerDown={onPointerDown}
        />
      </>,
    );
    expect(
      screen.getByRole("slider", { name: "Zoom window" }),
    ).toBeInTheDocument();
    expect(document.querySelector('[data-slot="slider-label"]')).toBeNull();
    const control = stubGeometry();
    pointer("pointerDown", control, 10);
    expect(onPointerDown).toHaveBeenCalledTimes(1);
  });
});
