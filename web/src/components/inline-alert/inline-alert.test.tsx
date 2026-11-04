import { createRef } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";
import { renderHook, screen } from "@testing-library/react";

import { Link } from "@/components/link";
import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  InlineAlert,
  useInlineAlertMessages,
  inlineAlertRole,
  type InlineAlertInsertion,
  type InlineAlertTone,
} from "./index";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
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

const TONES: InlineAlertTone[] = ["info", "success", "warning", "error"];
const INSERTIONS: InlineAlertInsertion[] = [
  "static",
  "dynamic",
  "after-action",
];
const root = (c: HTMLElement) =>
  c.querySelector('[data-slot="inline-alert"]') as HTMLElement;

// Type-only cases: never called (V4, V5).
export function typeOnly() {
  // @ts-expect-error the action has no variant
  <InlineAlert action={{ label: "Go", onClick: () => {}, variant: "danger" }}>
    x
  </InlineAlert>;
  // @ts-expect-error the action has no tone
  <InlineAlert action={{ label: "Go", onClick: () => {}, tone: "error" }}>
    x
  </InlineAlert>;
  // @ts-expect-error a second action is not a prop
  <InlineAlert actions={[]}>x</InlineAlert>;
  // @ts-expect-error onDismiss is not allowed on an error
  <InlineAlert tone="error" onDismiss={() => {}}>
    x
  </InlineAlert>;
  // @ts-expect-error role is derived
  <InlineAlert role="alert">x</InlineAlert>;
  // @ts-expect-error tone, not variant
  <InlineAlert variant="error">x</InlineAlert>;
  // @ts-expect-error the action needs onClick or href
  <InlineAlert action={{ label: "Go" }}>x</InlineAlert>;
}

describe("InlineAlert", () => {
  it("V1 CC-12 CC-13 CC-14 CC-20 [unit] ref, className last, style, data-tone and data attributes", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <InlineAlert
        ref={ref}
        tone="warning"
        className="max-w-form"
        style={{ marginTop: 3 }}
        data-x="1"
        id="a1"
      >
        Body
      </InlineAlert>,
    );
    const el = root(container);
    expect(ref.current).toBe(el);
    expect(el).toHaveAttribute("data-tone", "warning");
    expect(el).toHaveAttribute("data-x", "1");
    expect(el).toHaveAttribute("id", "a1");
    expect(el.style.marginTop).toBe("3px");
    expect(el.className.split(" ").at(-1)).toBe("max-w-form");
    expect(el.tagName).toBe("DIV");
  });

  it("V1 CC-20 [unit] the default tone is info", () => {
    const { container } = renderWithProviders(<InlineAlert>Body</InlineAlert>);
    expect(root(container)).toHaveAttribute("data-tone", "info");
  });

  it("V2 ALT-01 [axe] each tone shows a distinct glyph, a tone label and its own tint", async () => {
    const glyphs = new Set<string>();
    const tints = new Set<string>();
    for (const tone of TONES) {
      const { container, unmount } = renderWithProviders(
        <InlineAlert tone={tone} title="Title">
          Body
        </InlineAlert>,
      );
      const svg = root(container).querySelector(
        '[data-slot="inline-alert-glyph"] svg',
      )!;
      expect(svg).toHaveAttribute("aria-hidden", "true");
      glyphs.add(svg.innerHTML);
      const bg = root(container)
        .className.split(" ")
        .find((c) => c.startsWith("bg-"))!;
      tints.add(bg);
      const label = container.querySelector(
        '[data-slot="inline-alert-label"]',
      ) as HTMLElement;
      expect(label).toHaveClass("sr-only");
      expect(label.textContent).toBe(
        `${
          {
            info: "Information",
            success: "Success",
            warning: "Warning",
            error: "Error",
          }[tone]
        }: `,
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
    expect(glyphs.size).toBe(4);
    expect(tints.size).toBe(4);
  });

  it("V2 ALT-01 [unit] tint classes per tone", () => {
    const want = {
      info: "bg-bg-subtle",
      success: "bg-verdict-allow-bg",
      warning: "bg-verdict-quarantine-bg",
      error: "bg-verdict-block-bg",
    } as const;
    for (const tone of TONES) {
      const { container, unmount } = renderWithProviders(
        <InlineAlert tone={tone}>Body</InlineAlert>,
      );
      expect(root(container)).toHaveClass(want[tone]);
      unmount();
    }
  });

  it("V3 ALT-05 [axe] inlineAlertRole full table", () => {
    for (const tone of TONES) {
      expect(inlineAlertRole(tone, "static")).toBeUndefined();
      expect(inlineAlertRole(tone, "dynamic")).toBe("status");
      expect(inlineAlertRole(tone, "after-action")).toBe(
        tone === "error" || tone === "warning" ? "alert" : "status",
      );
    }
  });

  it("V3 ALT-05 [axe] the rendered role follows the table, static has none, and axe is clean", async () => {
    for (const tone of TONES) {
      for (const insertion of INSERTIONS) {
        const { container, unmount } = renderWithProviders(
          <InlineAlert tone={tone} insertion={insertion} title="T">
            Body
          </InlineAlert>,
        );
        const role = inlineAlertRole(tone, insertion);
        if (role) expect(root(container)).toHaveAttribute("role", role);
        else expect(root(container)).not.toHaveAttribute("role");
        expect(await axe(container)).toHaveNoViolations();
        unmount();
      }
    }
  });

  it("V3 ALT-05 [unit] the role is reachable by its accessible name", () => {
    const { container } = renderWithProviders(
      <InlineAlert tone="error" insertion="after-action" title="Failed">
        Body
      </InlineAlert>,
    );
    const el = root(container);
    expect(el).toHaveAttribute("role", "alert");
    expect(el).toHaveTextContent("Error: Failed");
  });

  it("V4 ALT-03 [unit] one action button, loading sets aria-busy on the button", () => {
    const onClick = vi.fn();
    const { getAllByRole, getByRole, rerender } = renderWithProviders(
      <InlineAlert action={{ label: "Retry test", onClick }}>Body</InlineAlert>,
    );
    expect(getAllByRole("button")).toHaveLength(1);
    const btn = getByRole("button", { name: "Retry test" });
    expect(btn).not.toHaveAttribute("aria-busy");
    rerender(
      <InlineAlert action={{ label: "Retry test", onClick, loading: true }}>
        Body
      </InlineAlert>,
    );
    expect(getByRole("button", { name: "Retry test" })).toHaveAttribute(
      "aria-busy",
      "true",
    );
  });

  it("V4 ALT-03 [unit] the action activates with Enter and Space", async () => {
    const onClick = vi.fn();
    const { user, getByRole } = renderWithProviders(
      <InlineAlert action={{ label: "Retry test", onClick }}>Body</InlineAlert>,
    );
    getByRole("button", { name: "Retry test" }).focus();
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onClick).toHaveBeenCalledTimes(2);
  });

  it("V4 ALT-03 [unit] a href action is a link with the label", () => {
    const { getByRole } = renderWithProviders(
      <InlineAlert action={{ label: "Open Access", href: "#access" }}>
        Body
      </InlineAlert>,
    );
    expect(getByRole("link", { name: "Open Access" })).toHaveAttribute(
      "href",
      "#access",
    );
  });

  it("V5 ALT-06 [unit] an error renders no dismiss, the other tones dismiss", async () => {
    const onDismiss = vi.fn();
    const err = renderWithProviders(
      <InlineAlert tone="error">Body</InlineAlert>,
    );
    expect(err.queryByRole("button", { name: "Dismiss message" })).toBeNull();
    err.unmount();
    for (const tone of ["info", "success", "warning"] as const) {
      const { user, getByRole, unmount } = renderWithProviders(
        <InlineAlert tone={tone} onDismiss={onDismiss}>
          Body
        </InlineAlert>,
      );
      await user.click(getByRole("button", { name: "Dismiss message" }));
      unmount();
    }
    expect(onDismiss).toHaveBeenCalledTimes(3);
  });

  it("V5 ALT-06 [unit] no onDismiss means no dismiss control", () => {
    const { queryByRole } = renderWithProviders(
      <InlineAlert>Body</InlineAlert>,
    );
    expect(queryByRole("button")).toBeNull();
  });

  it("V6 ALT-08 [keyboard] Tab order is action then dismiss, Enter dismisses", async () => {
    const onDismiss = vi.fn();
    const { user, getByRole } = renderWithProviders(
      <InlineAlert
        tone="warning"
        action={{ label: "Rotate credential", onClick: () => {} }}
        onDismiss={onDismiss}
      >
        Body
      </InlineAlert>,
    );
    await user.tab();
    expect(document.activeElement).toBe(
      getByRole("button", { name: "Rotate credential" }),
    );
    await user.tab();
    expect(document.activeElement).toBe(
      getByRole("button", { name: "Dismiss message" }),
    );
    await user.keyboard("{Enter}");
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("V6 ALT-08 [keyboard] the error summary has tabindex -1 and takes focus by ref, only after-action errors", () => {
    const ref = createRef<HTMLDivElement>();
    const { container, rerender } = renderWithProviders(
      <InlineAlert ref={ref} tone="error" insertion="after-action" title="S">
        <ul>
          <li>
            <Link href="#name">Name</Link>
          </li>
        </ul>
      </InlineAlert>,
    );
    expect(root(container)).toHaveAttribute("tabindex", "-1");
    ref.current!.focus();
    expect(document.activeElement).toBe(ref.current);
    for (const [tone, insertion] of [
      ["error", "static"],
      ["error", "dynamic"],
      ["warning", "after-action"],
    ] as const) {
      rerender(
        <InlineAlert tone={tone} insertion={insertion}>
          Body
        </InlineAlert>,
      );
      expect(root(container)).not.toHaveAttribute("tabindex");
    }
  });

  it("V7 ALT-04 [unit] four alerts under one main warn once", () => {
    renderWithProviders(
      <main>
        <InlineAlert>1</InlineAlert>
        <InlineAlert>2</InlineAlert>
        <InlineAlert>3</InlineAlert>
        <InlineAlert>4</InlineAlert>
        <InlineAlert>5</InlineAlert>
      </main>,
    );
    const calls = warns.mock.calls.filter((c) =>
      String(c[0]).includes("ALT-04"),
    );
    expect(calls).toHaveLength(1);
  });

  it("V7 ALT-04 [unit] three under one main do not warn; a dialog body counts on its own", () => {
    renderWithProviders(
      <main>
        <InlineAlert>1</InlineAlert>
        <InlineAlert>2</InlineAlert>
        <InlineAlert>3</InlineAlert>
        <div data-slot="dialog-body">
          <InlineAlert>4</InlineAlert>
        </div>
      </main>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V8 ALT-07 [unit] an alert inside an alert, card or banner warns", () => {
    for (const slot of ["inline-alert", "card", "banner"]) {
      resetWarnOnce();
      warns.mockClear();
      const { unmount } = renderWithProviders(
        <div data-slot={slot}>
          <InlineAlert>Inner</InlineAlert>
        </div>,
      );
      expect(
        warns.mock.calls.filter((c) => String(c[0]).includes("ALT-07")),
      ).toHaveLength(1);
      unmount();
    }
  });

  it("V8 ALT-07 [unit] a plain host does not warn", () => {
    renderWithProviders(
      <section>
        <InlineAlert>Inner</InlineAlert>
      </section>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V9 ALT-02 [unit] long body text is present in full and never truncated", () => {
    const long = "npmjs did not answer within 10 s. ".repeat(20).trim();
    const { container } = renderWithProviders(
      <InlineAlert title="A title of six words here">{long}</InlineAlert>,
    );
    expect(container.textContent).toContain(long);
    expect(root(container).innerHTML).not.toMatch(
      /truncate|line-clamp|text-ellipsis/,
    );
  });

  it("V10 CC-36 [unit] messages override the labels", async () => {
    const { container, getByRole } = renderWithProviders(
      <InlineAlert
        tone="success"
        onDismiss={() => {}}
        messages={{ successLabel: "Fertig", dismissLabel: "Schliessen" }}
      >
        Body
      </InlineAlert>,
    );
    expect(
      container.querySelector('[data-slot="inline-alert-label"]')!.textContent,
    ).toBe("Fertig: ");
    expect(getByRole("button", { name: "Schliessen" })).toBeInTheDocument();
  });

  it("CC-36: the default copy reads in English", () => {
    const { result } = renderHook(() => useInlineAlertMessages(), {
      wrapper: AppProviders,
    });
    expect(result.current.dismissLabel).toBe("Dismiss message");
  });

  it("CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        {(["info", "success", "warning"] as const).map((tone) => (
          <InlineAlert key={tone} tone={tone} onDismiss={() => {}}>
            {`Fixture ${tone} text`}
          </InlineAlert>
        ))}
        <InlineAlert tone="error">Fixture error text</InlineAlert>
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(
      untranslatedText(container, { allow: [/^Fixture \w+ text$/] }),
    ).toEqual([]);
  });

  it("V11 CC-45 [axe] every tone with title, action and dismiss is axe clean", async () => {
    for (const tone of TONES) {
      const { container, unmount } = renderWithProviders(
        tone === "error" ? (
          <InlineAlert
            tone="error"
            insertion="after-action"
            title="Connection test failed"
            action={{ label: "Retry test", onClick: () => {} }}
          >
            Body
          </InlineAlert>
        ) : (
          <InlineAlert
            tone={tone}
            insertion="dynamic"
            title="Title"
            action={{ label: "Act", onClick: () => {} }}
            onDismiss={() => {}}
          >
            Body
          </InlineAlert>
        ),
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("CC-45 [unit] the parts carry their data-slot", () => {
    const { container } = renderWithProviders(
      <InlineAlert
        title="T"
        action={{ label: "A", onClick: () => {} }}
        onDismiss={() => {}}
      >
        Body
      </InlineAlert>,
    );
    for (const s of [
      "inline-alert-glyph",
      "inline-alert-label",
      "inline-alert-title",
      "inline-alert-body",
      "inline-alert-action",
      "inline-alert-dismiss",
    ]) {
      expect(container.querySelector(`[data-slot="${s}"]`)).not.toBeNull();
    }
  });

  it("CC-45 [unit] after-action fades in, static and dynamic do not (G-87)", () => {
    const cls = (i: InlineAlertInsertion) => {
      const { container, unmount } = renderWithProviders(
        <InlineAlert insertion={i}>Body</InlineAlert>,
      );
      const c = root(container).className;
      unmount();
      return c;
    };
    expect(cls("after-action")).toContain("animate-in");
    expect(cls("after-action")).toContain("motion-reduce:animate-none");
    expect(cls("static")).not.toContain("animate-in");
    expect(cls("dynamic")).not.toContain("animate-in");
  });
});
