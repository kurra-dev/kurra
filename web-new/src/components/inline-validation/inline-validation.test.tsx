import { createRef, type ReactElement } from "react";
import { renderHook, act } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { axe, renderWithProviders } from "@/test/render";

import {
  ERROR_SUMMARY_THRESHOLD,
  InlineValidation,
  useInlineValidationMessages,
  focusFirstInvalidControl,
  needsErrorSummary,
  shouldValidate,
  useValidationTiming,
  type ValidationEvent,
} from "./index";

// The component has no default copy of its own: the caller's text renders as given.
describe("InlineValidation copy", () => {
  it("has no default messages", () => {
    const { result } = renderHook(() => useInlineValidationMessages(), {
      wrapper: AppProviders,
    });
    expect(result.current).toEqual({});
  });
});

// Several renders per case: the shared providers are single-instance, and this component needs none.
const renderBare = (ui: ReactElement) =>
  renderWithProviders(ui, { providers: false });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V11 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const msg = (c: HTMLElement) =>
  c.querySelector('[data-slot="inline-validation"]') as HTMLElement;

// Type-only cases: never called (V4, V8).
export function typeOnly() {
  // @ts-expect-error loading is only valid with tone neutral
  <InlineValidation id="a" tone="error" loading>
    x
  </InlineValidation>;
  // @ts-expect-error neutral requires loading
  <InlineValidation id="a" tone="neutral">
    x
  </InlineValidation>;
  // @ts-expect-error role is forbidden
  <InlineValidation id="a" role="alert">
    x
  </InlineValidation>;
  // @ts-expect-error id is required
  <InlineValidation>x</InlineValidation>;
}

describe("shouldValidate and useValidationTiming", () => {
  it("V1 VAL-01 [unit] shouldValidate table for both triggers", () => {
    const ev: ValidationEvent[] = [
      "focus",
      "input",
      "blur",
      "change",
      "submit",
    ];
    const run = (t: "blur" | "change", showedError: boolean) =>
      ev.map((e) => shouldValidate({ showedError }, e, t));
    expect(run("blur", false)).toEqual([false, false, true, false, true]);
    expect(run("blur", true)).toEqual([false, true, true, true, true]);
    expect(run("change", false)).toEqual([false, false, false, true, true]);
    expect(run("change", true)).toEqual([false, true, true, true, true]);
  });

  it("V2 VAL-01 [unit] focus and the first keystroke do nothing, blur validates, live after an error, reset", () => {
    const { result } = renderHook(() => useValidationTiming("blur"));
    const t = result.current;
    expect(t.shouldValidate("focus")).toBe(false);
    expect(t.shouldValidate("input")).toBe(false);
    expect(t.shouldValidate("blur")).toBe(true);
    act(() => t.reportResult(false));
    expect(t.shouldValidate("input")).toBe(true);
    act(() => t.reportResult(true));
    expect(t.shouldValidate("input")).toBe(true);
    act(() => t.reset());
    expect(t.shouldValidate("input")).toBe(false);
    expect(t.shouldValidate("blur")).toBe(true);
    expect(result.current).toBe(t);
  });
});

describe("InlineValidation", () => {
  it("V3 VAL-05 [unit] each tone renders its glyph (aria-hidden) and text", () => {
    const tones = ["error", "warning", "success"] as const;
    for (const tone of tones) {
      const { container, unmount } = renderBare(
        <InlineValidation id={`m-${tone}`} tone={tone}>
          Message {tone}
        </InlineValidation>,
      );
      const p = msg(container);
      expect(p).toHaveAttribute("data-tone", tone);
      expect(p).toHaveTextContent(`Message ${tone}`);
      const glyph = p.querySelector("svg");
      expect(glyph).toHaveAttribute("aria-hidden", "true");
      expect(glyph).toHaveAttribute("data-size", "12");
      unmount();
    }
    const { container } = renderBare(
      <InlineValidation id="d">Default</InlineValidation>,
    );
    expect(msg(container)).toHaveAttribute("data-tone", "error");
    expect(
      msg(container).querySelector("svg")?.getAttribute("class"),
    ).toContain("lucide-octagon-alert");
  });

  it("V3 VAL-03 [unit] an error paired with a control is wired by id", () => {
    const { getByLabelText } = renderBare(
      <>
        <label htmlFor="n">Token name</label>
        <input id="n" aria-invalid="true" aria-describedby="n-msg" />
        <InlineValidation id="n-msg">
          Names can&apos;t contain spaces.
        </InlineValidation>
      </>,
    );
    const input = getByLabelText("Token name");
    expect(input).toHaveAccessibleDescription("Names can't contain spaces.");
    expect(input).toBeInvalid();
  });

  it("V4 CC-42 [unit] neutral loading sets data-loading, aria-busy and the spinner glyph", () => {
    const { container } = renderBare(
      <InlineValidation id="p" tone="neutral" loading>
        Checking npmjs
      </InlineValidation>,
    );
    const p = msg(container);
    expect(p).toHaveAttribute("data-loading", "");
    expect(p).toHaveAttribute("aria-busy", "true");
    expect(p.querySelector("svg")).toHaveClass(
      "animate-spin",
      "motion-reduce:animate-none",
    );
    const { container: c2 } = renderBare(
      <InlineValidation id="q" tone="success">
        ok
      </InlineValidation>,
    );
    expect(msg(c2)).not.toHaveAttribute("aria-busy");
    expect(msg(c2)).not.toHaveAttribute("data-loading");
  });

  it("V5 VAL-03 [unit] merges with existing descriptions and never touches typed input", async () => {
    const { user, getByLabelText } = renderBare(
      <>
        <label htmlFor="n">Token name</label>
        <input id="n" aria-invalid="true" aria-describedby="help n-msg" />
        <div id="help">Lowercase letters.</div>
        <InlineValidation id="n-msg">
          Names can&apos;t contain spaces.
        </InlineValidation>
      </>,
    );
    const input = getByLabelText("Token name") as HTMLInputElement;
    await user.type(input, "ci token");
    expect(input.value).toBe("ci token");
    expect(input).toHaveAccessibleDescription(
      "Lowercase letters. Names can't contain spaces.",
    );
  });

  it("V6 VAL-06 [keyboard] focusFirstInvalidControl focuses the first enabled visible invalid control", () => {
    const { container } = renderBare(
      <form>
        <input aria-label="a" />
        <input aria-label="b" aria-invalid="true" disabled />
        <input aria-label="c" aria-invalid="true" hidden />
        <div hidden>
          <input aria-label="d" aria-invalid="true" />
        </div>
        <input aria-label="e" aria-invalid="true" />
        <input aria-label="f" aria-invalid="true" />
      </form>,
    );
    const el = focusFirstInvalidControl(container);
    expect(el).toBe(document.activeElement);
    expect(el).toHaveAccessibleName("e");
    const empty = document.createElement("div");
    expect(focusFirstInvalidControl(empty)).toBeNull();
  });

  it("V7 VAL-06 [unit] needsErrorSummary from 3", () => {
    expect(ERROR_SUMMARY_THRESHOLD).toBe(3);
    expect(needsErrorSummary(2)).toBe(false);
    expect(needsErrorSummary(3)).toBe(true);
    expect(needsErrorSummary(4)).toBe(true);
  });

  it("V8 VAL-07 [axe] no role and no aria-live on the message", async () => {
    const { container } = renderBare(
      <InlineValidation id="m">
        Enter a URL that starts with https://.
      </InlineValidation>,
    );
    const p = msg(container);
    expect(p).not.toHaveAttribute("role");
    expect(p).not.toHaveAttribute("aria-live");
    expect(p.tagName).toBe("P");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 VAL-04 [unit] long text is present in full, never truncated, and bad copy warns in dev", () => {
    const long =
      "platform-npm is already used by another upstream in this tenant. "
        .repeat(4)
        .trim();
    const { container } = renderBare(
      <InlineValidation id="m">{long}</InlineValidation>,
    );
    expect(msg(container)).toHaveTextContent(long);
    expect(msg(container).outerHTML).not.toMatch(
      /truncate|line-clamp|text-ellipsis/,
    );
    expect(warns).not.toHaveBeenCalled();
    renderBare(<InlineValidation id="x">Invalid</InlineValidation>);
    renderBare(<InlineValidation id="y">Something broke!</InlineValidation>);
    expect(warns).toHaveBeenCalledTimes(2);
  });

  it("V9 VAL-08 [unit] success is documented for async only: renders as a plain success tone", () => {
    const { container } = renderBare(
      <InlineValidation id="m" tone="success">
        npmjs is reachable
      </InlineValidation>,
    );
    expect(msg(container)).toHaveAttribute("data-tone", "success");
  });

  it("V10 CC-12 CC-13 CC-14 CC-20 [unit] ref, className last, style, data-* and native props", () => {
    const ref = createRef<HTMLParagraphElement>();
    const { container } = renderBare(
      <InlineValidation
        id="m"
        ref={ref}
        className="mt-1 text-fg-default"
        style={{ maxWidth: 200 }}
        data-x="1"
        title="t"
      >
        hi
      </InlineValidation>,
    );
    const p = msg(container);
    expect(ref.current).toBe(p);
    expect(p).toHaveClass("mt-1", "flex");
    expect(p).toHaveClass("text-fg-default");
    expect(p).not.toHaveClass("text-verdict-block");
    expect(p).toHaveStyle({ maxWidth: "200px" });
    expect(p).toHaveAttribute("data-x", "1");
    expect(p).toHaveAttribute("id", "m");
    expect(p).toHaveAttribute("title", "t");
  });

  it("V11 CC-45 [axe] jest-axe for every tone next to a labelled input", async () => {
    for (const tone of ["error", "warning", "success", "pending"] as const) {
      const invalid = tone === "error";
      const { container, unmount } = renderBare(
        <div>
          <label htmlFor={`i-${tone}`}>Upstream URL</label>
          <input
            id={`i-${tone}`}
            aria-invalid={invalid ? true : undefined}
            aria-busy={tone === "pending" ? true : undefined}
            aria-describedby={`m-${tone}`}
          />
          {tone === "pending" ? (
            <InlineValidation id={`m-${tone}`} tone="neutral" loading>
              Checking npmjs
            </InlineValidation>
          ) : (
            <InlineValidation id={`m-${tone}`} tone={tone}>
              Message text
            </InlineValidation>
          )}
        </div>,
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });
});
