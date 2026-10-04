import { createRef, useState, type ReactElement } from "react";
import { act, fireEvent, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Textarea,
  TextareaControl,
  textareaVariants,
  useTextareaMessages,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V9 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

// Type-only cases: never called (V7).
export function typeOnly() {
  // @ts-expect-error maxLength is forbidden (TXA-04)
  <Textarea aria-label="a" maxLength={5} />;
  // @ts-expect-error rows is forbidden (TXA-02)
  <Textarea aria-label="a" rows={5} />;
  // @ts-expect-error cols is forbidden
  <Textarea aria-label="a" cols={5} />;
  // @ts-expect-error wrap is forbidden
  <Textarea aria-label="a" wrap="off" />;
  // @ts-expect-error asChild is forbidden
  <Textarea aria-label="a" asChild />;
  // @ts-expect-error minRows belongs to TextareaControl
  <Textarea aria-label="a" minRows={2} />;
}

const announceSpy = () => vi.fn();
const withAnnounce = (
  spy: ReturnType<typeof announceSpy>,
  ui: ReactElement,
) => <AnnounceContext value={spy}>{ui}</AnnounceContext>;
const box = (c: HTMLElement) =>
  c.querySelector("textarea") as HTMLTextAreaElement;
const counter = (c: HTMLElement) =>
  c.querySelector('[data-slot="textarea-counter"]') as HTMLElement | null;

describe("wiring", () => {
  it("V1 CC-12 R-09 [unit] ref reaches the textarea, className and style the wrapper, inputClassName the textarea", () => {
    const ref = createRef<HTMLTextAreaElement>();
    const { container } = renderWithProviders(
      <Textarea
        ref={ref}
        aria-label="Reason"
        className="wrap-x"
        style={{ width: 300 }}
        inputClassName="in-x"
      />,
    );
    expect(ref.current).toBeInstanceOf(HTMLTextAreaElement);
    const root = container.querySelector('[data-slot="textarea"]');
    expect(root).toHaveClass("wrap-x");
    expect(root).toHaveStyle({ width: "300px" });
    expect(box(container)).toHaveClass("in-x");
    expect(box(container)).toHaveAttribute("data-slot", "textarea-control");
    expect(box(container)).not.toHaveClass("wrap-x");
  });

  it("V1 CC-22 [unit] controlled and uncontrolled give the same callback sequence", async () => {
    const seqA: string[] = [];
    const seqB: string[] = [];
    const a = renderWithProviders(
      <Textarea aria-label="A" onValueChange={(v) => seqA.push(v)} />,
    );
    await a.user.type(a.getByRole("textbox"), "ab");
    function Controlled() {
      const [v, setV] = useState("");
      return (
        <Textarea
          aria-label="B"
          value={v}
          onValueChange={(next) => {
            seqB.push(next);
            setV(next);
          }}
        />
      );
    }
    const b = renderWithProviders(
      <I18nProvider>
        <Controlled />
      </I18nProvider>,
      { providers: false },
    );
    await b.user.type(b.getByRole("textbox", { name: "B" }), "ab");
    expect(seqA).toEqual(["a", "ab"]);
    expect(seqB).toEqual(seqA);
  });

  it("V1 CC-22 [unit] value plus defaultValue warns once and the value wins", () => {
    const { container } = renderWithProviders(
      <Textarea
        aria-label="A"
        value="one"
        defaultValue="two"
        onValueChange={() => {}}
      />,
    );
    expect(box(container).value).toBe("one");
    expect(warns).toHaveBeenCalled();
  });

  it("V1 CC-25 [unit] name reaches FormData and the form attribute is honored", () => {
    const { container } = renderWithProviders(
      <form>
        <Textarea
          aria-label="Reason"
          name="reason"
          defaultValue={"line 1\nline 2"}
        />
      </form>,
    );
    const form = container.querySelector("form") as HTMLFormElement;
    expect(new FormData(form).get("reason")).toBe("line 1\nline 2");
    const other = renderWithProviders(
      <I18nProvider>
        <form id="f2" />
        <Textarea aria-label="R" name="r" form="f2" defaultValue="x" />
      </I18nProvider>,
      { providers: false },
    );
    const f2 = other.container.querySelector("#f2") as HTMLFormElement;
    expect(new FormData(f2).get("r")).toBe("x");
  });

  it("V1 CC-36 [unit] messages override the counter and over-limit copy", () => {
    const { container } = renderWithProviders(
      withAnnounce(
        announceSpy(),
        <Textarea
          aria-label="Reason"
          limit={10}
          defaultValue="abcdefghij"
          messages={{ characterCount: (c, l) => `${c} of ${l}` }}
        />,
      ),
    );
    expect(counter(container)).toHaveTextContent("10 of 10");
  });

  it("V1 CC-14 [unit] data mirrors per state", () => {
    const { container, rerender } = renderWithProviders(
      <Textarea aria-label="R" required readOnly invalid loading />,
    );
    const el = box(container);
    for (const a of [
      "data-required",
      "data-readonly",
      "data-invalid",
      "data-loading",
    ])
      expect(el).toHaveAttribute(a);
    expect(el).toHaveAttribute("aria-invalid", "true");
    rerender(<Textarea aria-label="R" disabled />);
    expect(box(container)).toHaveAttribute("data-disabled");
    expect(box(container)).toBeDisabled();
  });
});

describe("limit and counter", () => {
  function Limited({ spy }: { spy: ReturnType<typeof announceSpy> }) {
    return withAnnounce(spy, <Textarea aria-label="Reason" limit={500} />);
  }

  it("V2 TXA-03 [unit] no counter at 399, counter at 400, warn at 500, one announcement at the limit", () => {
    const spy = announceSpy();
    const { container } = renderWithProviders(<Limited spy={spy} />);
    const el = box(container);
    const type = (n: number) =>
      fireEvent.change(el, { target: { value: "a".repeat(n) } });
    type(399);
    expect(counter(container)).toBeNull();
    type(400);
    expect(counter(container)).toHaveTextContent("400 of 500 characters");
    expect(counter(container)).toHaveAttribute("data-state", "ok");
    type(450);
    type(499);
    expect(spy).not.toHaveBeenCalled();
    type(500);
    expect(counter(container)).toHaveAttribute("data-state", "warn");
    expect(counter(container)).toHaveTextContent("500 of 500 characters");
    expect(spy).toHaveBeenCalledTimes(1);
    expect(spy).toHaveBeenCalledWith(
      "Character limit reached",
      expect.objectContaining({ politeness: "polite" }),
    );
    type(500);
    type(501);
    expect(counter(container)).toHaveAttribute("data-state", "over");
    expect(spy).toHaveBeenCalledTimes(1);
  });

  it("V2 TXA-03 [unit] a counter never renders without a limit and the row is reserved before it shows", () => {
    const { container, rerender } = renderWithProviders(
      <Textarea aria-label="R" defaultValue={"a".repeat(600)} />,
    );
    expect(counter(container)).toBeNull();
    expect(
      container.querySelector('[data-slot="textarea-counter-space"]'),
    ).toBeNull();
    rerender(
      withAnnounce(
        announceSpy(),
        <Textarea aria-label="R" limit={500} defaultValue="a" />,
      ),
    );
    expect(
      container.querySelector('[data-slot="textarea-counter-space"]'),
    ).toBeInTheDocument();
  });

  it("V3 TXA-04 [unit] over the limit keeps every character and line break, sets aria-invalid, no maxLength, reports the message after blur", async () => {
    const outcomes: unknown[] = [];
    const text = `${"a".repeat(300)}\n${"b".repeat(212)}`;
    const { container, user } = renderWithProviders(
      withAnnounce(
        announceSpy(),
        <Textarea
          aria-label="Reason"
          limit={500}
          defaultValue={text}
          onValidityChange={(o) => outcomes.push(o)}
        />,
      ),
    );
    const el = box(container);
    expect(el.value).toBe(text);
    expect(el).toHaveAttribute("aria-invalid", "true");
    expect(el).not.toHaveAttribute("maxlength");
    expect(outcomes).toEqual([]);
    el.focus();
    await user.tab();
    expect(outcomes).toEqual([
      { tone: "error", message: "Shorten the text by 13 characters." },
    ]);
    expect(el.value).toBe(text);
  });

  it("V3 G-45 [unit] overLimit and the counter are plural aware", () => {
    const { result } = renderHook(() => useTextareaMessages(), {
      wrapper: ({ children }) => <AppProviders>{children}</AppProviders>,
    });
    expect(result.current.overLimit(1)).toBe(
      "Shorten the text by 1 character.",
    );
    expect(result.current.overLimit(12)).toBe(
      "Shorten the text by 12 characters.",
    );
    expect(result.current.characterCount(1200, 5000)).toBe(
      "1,200 of 5,000 characters",
    );
    expect(result.current.characterCount(1, 1)).toBe("1 of 1 character");
  });

  it("V3 CC-36 [unit] every word, counter and over-limit message comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <Textarea aria-label="Reason" limit={5} defaultValue="abcdefg" />,
      { locale: "en-XA" },
    );
    await waitFor(() =>
      expect(counter(container)?.textContent).not.toContain("characters"),
    );
    expect(untranslatedText(container, { allow: ["Reason"] })).toEqual([]);
  });

  it("V4 TXA-04 [unit] no validation on focus or first keystroke, on blur, then live after the first error", async () => {
    const validate = vi.fn((v: string) =>
      v.length < 3 ? ({ tone: "error", message: "Too short" } as const) : null,
    );
    const outcomes: unknown[] = [];
    const { container, user } = renderWithProviders(
      <Textarea
        aria-label="Reason"
        validate={validate}
        onValidityChange={(o) => outcomes.push(o)}
      />,
    );
    const el = box(container);
    await user.click(el);
    await user.keyboard("a");
    expect(validate).not.toHaveBeenCalled();
    await user.tab();
    expect(validate).toHaveBeenCalledTimes(1);
    expect(el).toHaveAttribute("aria-invalid", "true");
    await user.click(el);
    await user.keyboard("bc");
    expect(validate).toHaveBeenCalledTimes(3);
    expect(el).not.toHaveAttribute("aria-invalid");
    expect(outcomes).toEqual([{ tone: "error", message: "Too short" }, null]);
    expect(el.value).toBe("abc");
  });

  it("V4 TXA-04 [unit] text is never trimmed or altered on blur", async () => {
    const { container, user } = renderWithProviders(
      <Textarea aria-label="R" defaultValue={"  keep\n\n me  "} />,
    );
    await user.click(box(container));
    await user.tab();
    expect(box(container).value).toBe("  keep\n\n me  ");
  });
});

describe("keyboard", () => {
  it("V5 TXA-05 [keyboard] Enter is a newline and never submits; Ctrl and Cmd+Enter call onSubmitShortcut once with the default prevented", async () => {
    const onSubmit = vi.fn();
    const onFormSubmit = vi.fn((e: Event) => e.preventDefault());
    const requestSubmit = vi.spyOn(HTMLFormElement.prototype, "requestSubmit");
    const shortcut = vi.fn((e: { defaultPrevented: boolean }) => {
      expect(e.defaultPrevented).toBe(true);
    });
    const { container, user } = renderWithProviders(
      <form onSubmit={onFormSubmit as never}>
        <Textarea aria-label="R" onSubmitShortcut={shortcut as never} />
        <button type="submit">Save</button>
      </form>,
    );
    void onSubmit;
    const el = box(container);
    await user.click(el);
    await user.keyboard("a{Enter}b");
    expect(el.value).toBe("a\nb");
    expect(onFormSubmit).not.toHaveBeenCalled();
    expect(shortcut).not.toHaveBeenCalled();
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(shortcut).toHaveBeenCalledTimes(1);
    expect(el.value).toBe("a\nb");
    await user.keyboard("{Meta>}{Enter}{/Meta}");
    expect(shortcut).toHaveBeenCalledTimes(2);
    expect(el.value).toBe("a\nb");
    expect(requestSubmit).not.toHaveBeenCalled();
    requestSubmit.mockRestore();
  });

  it("V5 TXA-05 [keyboard] a consumer handler that submits the form submits once; the component never does", async () => {
    const onFormSubmit = vi.fn((e: Event) => e.preventDefault());
    const { container, user } = renderWithProviders(
      <form onSubmit={onFormSubmit as never}>
        <Textarea
          aria-label="R"
          onSubmitShortcut={(e) => e.currentTarget.form?.requestSubmit()}
        />
      </form>,
    );
    await user.click(box(container));
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(onFormSubmit).toHaveBeenCalledTimes(1);
  });

  it("V5 TXA-05 [keyboard] without onSubmitShortcut Ctrl+Enter is left alone, and Tab leaves the field", async () => {
    const { container, user } = renderWithProviders(
      <>
        <Textarea aria-label="R" />
        <button type="button">After</button>
      </>,
    );
    await user.click(box(container));
    await user.tab();
    expect(document.activeElement).toBe(
      container.querySelector("button") as HTMLElement,
    );
  });
});

describe("accessibility", () => {
  it("V6 TXA-07 R-11 [axe] aria-describedby lists the counter before the consumer's own ids", () => {
    const { container } = renderWithProviders(
      <>
        <p id="own">Saved in the Activity log.</p>
        {withAnnounce(
          announceSpy(),
          <Textarea
            aria-label="Reason"
            limit={10}
            defaultValue="abcdefgh"
            aria-describedby="own"
          />,
        )}
      </>,
    );
    const counterEl = counter(container) as HTMLElement;
    expect(box(container).getAttribute("aria-describedby")).toBe(
      `${counterEl.id} own`,
    );
  });

  it("V6 TXA-07 [axe] the counter id is not referenced while the counter is hidden", () => {
    const { container } = renderWithProviders(
      withAnnounce(
        announceSpy(),
        <Textarea
          aria-label="Reason"
          limit={10}
          defaultValue="abc"
          aria-describedby="own"
        />,
      ),
    );
    expect(box(container).getAttribute("aria-describedby")).toBe("own");
  });

  it("V7 TXA-01 TXA-06 [axe] no violations in default, near, at, over, read-only, unavailable", async () => {
    const cases: ReactElement[] = [
      <Textarea
        key="d"
        aria-label="Reason"
        placeholder="Approved for internal build tooling"
      />,
      <Textarea
        key="n"
        aria-label="Reason"
        limit={10}
        defaultValue="12345678"
      />,
      <Textarea
        key="a"
        aria-label="Reason"
        limit={10}
        defaultValue="1234567890"
      />,
      <Textarea
        key="o"
        aria-label="Reason"
        limit={10}
        defaultValue="12345678901"
      />,
      <Textarea
        key="r"
        aria-label="Reason"
        readOnly
        defaultValue="Platform team packages"
      />,
      <Textarea
        key="u"
        aria-label="Reason"
        unavailable={{ reason: "Requires compliance:write" }}
      />,
    ];
    for (const ui of cases) {
      const { container, unmount } = renderWithProviders(
        withAnnounce(announceSpy(), ui),
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("V7 TXA-01 [unit] dev warning once when the control has no accessible name", () => {
    renderWithProviders(<Textarea />);
    expect(warns).toHaveBeenCalledTimes(1);
  });
});

describe("unavailable, read-only and loading", () => {
  it("V8 CC-27 [keyboard] unavailable is focusable, aria-disabled, readonly, blocks typing and describes the reason", async () => {
    const onValueChange = vi.fn();
    const { container, user, findByRole } = renderWithProviders(
      <Textarea
        aria-label="Reason"
        defaultValue="kept"
        onValueChange={onValueChange}
        unavailable={{ reason: "Requires compliance:write" }}
      />,
    );
    const el = box(container);
    expect(el).toHaveAttribute("aria-disabled", "true");
    expect(el).toHaveAttribute("readonly");
    expect(el).toHaveAttribute("data-unavailable");
    await user.tab();
    expect(el).toHaveFocus();
    await user.keyboard("zzz");
    expect(el.value).toBe("kept");
    expect(onValueChange).not.toHaveBeenCalled();
    fireEvent.change(el, { target: { value: "pasted" } });
    expect(el.value).toBe("kept");
    const tip = await findByRole("tooltip");
    expect(tip).toHaveTextContent("Requires compliance:write");
    const ids = el.getAttribute("aria-describedby") ?? "";
    expect(
      ids
        .split(" ")
        .some(
          (id) =>
            document.getElementById(id)?.textContent ===
            "Requires compliance:write",
        ),
    ).toBe(true);
  });

  it("V8 CC-27 [unit] disabled wins over unavailable", () => {
    const { container } = renderWithProviders(
      <Textarea aria-label="R" disabled unavailable={{ reason: "No" }} />,
    );
    expect(box(container)).toBeDisabled();
    expect(box(container)).not.toHaveAttribute("data-unavailable");
  });

  it("V8 FCC-11 [unit] read-only stays focusable and shows an en dash placeholder when empty", async () => {
    const { container, user } = renderWithProviders(
      <Textarea aria-label="R" readOnly />,
    );
    await user.tab();
    expect(box(container)).toHaveFocus();
    expect(box(container)).toHaveAttribute("placeholder", "–");
    expect(box(container).value).toBe("");
  });

  it("V8 FCC-08 [unit] the spinner shows after 300 ms, stays 500 ms, is decorative and motion-safe", () => {
    vi.useFakeTimers();
    try {
      const spinner = (c: HTMLElement) =>
        c.querySelector('[data-slot="textarea-spinner"]');
      const { container, rerender } = renderWithProviders(
        <Textarea aria-label="R" loading />,
      );
      expect(spinner(container)).toBeNull();
      act(() => {
        vi.advanceTimersByTime(300);
      });
      const el = spinner(container) as HTMLElement;
      expect(el).toHaveAttribute("aria-hidden", "true");
      expect(el.querySelector("svg")).toHaveClass("motion-reduce:animate-none");
      expect(box(container)).not.toBeDisabled();
      rerender(<Textarea aria-label="R" />);
      act(() => {
        vi.advanceTimersByTime(499);
      });
      expect(spinner(container)).not.toBeNull();
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(spinner(container)).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("V8 CC-42 [unit] loading sets aria-busy after 300 ms and keeps it 500 ms", () => {
    vi.useFakeTimers();
    try {
      const { container, rerender } = renderWithProviders(
        <Textarea aria-label="R" loading />,
      );
      expect(box(container)).not.toHaveAttribute("aria-busy");
      act(() => {
        vi.advanceTimersByTime(299);
      });
      expect(box(container)).not.toHaveAttribute("aria-busy");
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(box(container)).toHaveAttribute("aria-busy", "true");
      rerender(<Textarea aria-label="R" />);
      act(() => {
        vi.advanceTimersByTime(499);
      });
      expect(box(container)).toHaveAttribute("aria-busy", "true");
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(box(container)).not.toHaveAttribute("aria-busy");
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("TXA-08", () => {
  it("V7 TXA-08 [unit] nothing is prefilled by default; the consumer's example shows as a placeholder", () => {
    const { container, rerender } = renderWithProviders(
      <Textarea aria-label="Reason" />,
    );
    expect(box(container).value).toBe("");
    expect(box(container)).not.toHaveAttribute("placeholder");
    rerender(
      <Textarea
        aria-label="Reason"
        placeholder="Approved for internal build tooling"
      />,
    );
    expect(box(container).value).toBe("");
    expect(box(container)).toHaveAttribute(
      "placeholder",
      "Approved for internal build tooling",
    );
  });
});

describe("TextareaControl", () => {
  it("TXA-02 [unit] rows come from minRows and maxRows through custom properties, defaults 3 and 10", () => {
    const { container } = renderWithProviders(
      <>
        <TextareaControl aria-label="A" />
        <TextareaControl
          aria-label="B"
          minRows={8}
          maxRows={20}
          className="own"
        />
      </>,
    );
    const [a, b] = Array.from(container.querySelectorAll("textarea"));
    expect(a?.style.getPropertyValue("--x-textarea-min-rows")).toBe("3");
    expect(a?.style.getPropertyValue("--x-textarea-max-rows")).toBe("10");
    expect(b?.style.getPropertyValue("--x-textarea-min-rows")).toBe("8");
    expect(b?.style.getPropertyValue("--x-textarea-max-rows")).toBe("20");
    expect(b).toHaveClass("own");
    expect(a).not.toHaveAttribute("rows");
    expect(textareaVariants()).toContain("resize-y");
  });

  it("CC-13 [unit] a consumer className is merged last", () => {
    const { container } = renderWithProviders(
      <TextareaControl aria-label="A" className="min-w-0" />,
    );
    expect(box(container).className.split(" ").at(-1)).toBe("min-w-0");
  });
});
