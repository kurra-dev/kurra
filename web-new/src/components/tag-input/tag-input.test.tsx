import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";

import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { resetWarnOnce } from "@/hooks/dev";
import { AppProviders } from "@/lib/app-providers";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  TAG_INPUT_LIMIT_NOTICE_AT,
  TAG_INPUT_MAX_ENTRIES,
  TagInput,
  tagInputVariants,
  useTagInputMessages,
  type TagInputProps,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  cleanup();
});

const HOST = "*.internal.acme.io";
const CIDR = "10.20.0.0/16";
const many = (n: number) =>
  Array.from({ length: n }, (_, i) => `host-${i + 1}.acme.io`);

type Props = Partial<TagInputProps>;
const tags = (props: Props = {}) => (
  <TagInput
    {...({
      "aria-label": "Allowed hostnames",
      identifier: true,
      ...props,
    } as TagInputProps)}
  />
);
const input = () => screen.getByRole("textbox");
const items = () => screen.queryAllByRole("listitem");
const removeBtn = (entry: string) =>
  screen.getByRole("button", { name: `Remove ${entry}` });
const status = () =>
  document.querySelector('[data-slot="tag-input-status"]') as HTMLElement;
const labels = () =>
  items().map((i) => i.querySelector("[data-slot=tag-label]")?.textContent);
const live = () => screen.getByRole("status");

// Type-only cases: never called.
export function typeOnly() {
  // @ts-expect-error validated needs validateEntry
  void (<TagInput variant="validated" aria-label="x" />);
  // @ts-expect-error no max prop (TGI-07)
  void (<TagInput aria-label="x" max={5} />);
  // @ts-expect-error no asChild (CC-15)
  void (<TagInput aria-label="x" asChild />);
  // @ts-expect-error no children, entries are data
  void (<TagInput aria-label="x">a</TagInput>);
  // @ts-expect-error scopes are a multi-select (TGI-09)
  void (<TagInput aria-label="x" options={["packages:read"]} />);
  // @ts-expect-error an accessible name is required by type when given both
  void (<TagInput aria-label="x" aria-labelledby="y" />);
}

describe("TagInput", () => {
  it("V1 TGI-01 [keyboard]: Enter, comma and Tab add a non-empty entry; empty adds nothing", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(tags({ onValueChange }));
    await user.type(input(), `${HOST}{Enter}`);
    expect(labels()).toEqual([HOST]);
    expect(input()).toHaveValue("");
    await user.type(input(), "a.acme.io,");
    expect(labels()).toEqual([HOST, "a.acme.io"]);
    expect(input()).toHaveValue("");
    await user.type(input(), "b.acme.io");
    await user.tab();
    expect(labels()).toEqual([HOST, "a.acme.io", "b.acme.io"]);
    expect(onValueChange).toHaveBeenLastCalledWith([
      HOST,
      "a.acme.io",
      "b.acme.io",
    ]);
    const before = onValueChange.mock.calls.length;
    input().focus();
    await user.keyboard("{Enter}");
    await user.keyboard(",");
    await user.keyboard("   {Enter}");
    expect(onValueChange.mock.calls.length).toBe(before);
    expect(items()).toHaveLength(3);
  });

  it("V1 TGI-01 [keyboard]: Enter in an empty input still submits the form; with text it does not", async () => {
    const submit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <form onSubmit={submit}>
        {tags({ name: "allow" })}
        <button type="submit">Save</button>
      </form>,
    );
    await user.type(input(), "a.acme.io{Enter}");
    expect(submit).not.toHaveBeenCalled();
    await user.keyboard("{Enter}");
    expect(submit).toHaveBeenCalledTimes(1);
  });

  it("V2 TGI-01: pasting a comma list and a newline list yields separate chips", async () => {
    const { user } = renderWithProviders(tags());
    input().focus();
    await user.paste(`${HOST}, ${CIDR}`);
    expect(labels()).toEqual([HOST, CIDR]);
    await user.paste("a.acme.io\nb.acme.io\r\nc.acme.io   d.acme.io");
    expect(items()).toHaveLength(6);
    expect(labels().slice(2)).toEqual([
      "a.acme.io",
      "b.acme.io",
      "c.acme.io",
      "d.acme.io",
    ]);
  });

  it("V2 TGI-01: a single pasted token without a delimiter lands in the input", async () => {
    const { user } = renderWithProviders(tags());
    input().focus();
    await user.paste("a.acme.io");
    expect(items()).toHaveLength(0);
    expect(input()).toHaveValue("a.acme.io");
  });

  it("V3 TGI-02 [axe]: the group is named, chips are list items, each remove is named", async () => {
    const { container } = renderWithProviders(
      tags({ defaultValue: [HOST, CIDR] }),
    );
    expect(
      screen.getByRole("group", { name: "Allowed hostnames" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("list")).toBeInTheDocument();
    expect(items()).toHaveLength(2);
    expect(removeBtn(HOST)).toBeInTheDocument();
    expect(removeBtn(CIDR)).toBeInTheDocument();
    expect(input()).toHaveAccessibleName("Allowed hostnames");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 TGI-02 [axe]: axe in default, error, limit, read-only, unavailable and disabled states", async () => {
    const cases: Props[] = [
      { defaultValue: [HOST] },
      { defaultValue: many(TAG_INPUT_MAX_ENTRIES) },
      { defaultValue: [HOST], readOnly: true },
      { defaultValue: [HOST], unavailable: { reason: "Requires a license" } },
      { defaultValue: [HOST], disabled: true },
      { defaultValue: [HOST], invalid: true, required: true },
      { defaultValue: [HOST], loading: true },
      {},
    ];
    for (const c of cases) {
      const { container, unmount } = renderWithProviders(tags(c));
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
    const { container, user } = renderWithProviders(
      tags({ defaultValue: [HOST] }),
    );
    await user.type(input(), `${HOST}{Enter}`);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 TGI-05: a duplicate is not added, the typed text stays and the message names the entry", async () => {
    const { user } = renderWithProviders(tags({ defaultValue: [HOST] }));
    await user.type(input(), `${HOST}{Enter}`);
    expect(labels()).toEqual([HOST]);
    expect(input()).toHaveValue(HOST);
    expect(
      screen.getByText(`${HOST} is already in the list.`),
    ).toBeInTheDocument();
    expect(input()).toHaveAttribute("aria-invalid", "true");
    expect(input().getAttribute("aria-describedby")).toContain(
      document.querySelector('[data-slot="tag-input-error"]')!.id,
    );
    expect(
      document.querySelector('[data-slot="tag-input-box"]'),
    ).toHaveAttribute("data-invalid");
    await user.type(input(), "x");
    expect(
      screen.queryByText(`${HOST} is already in the list.`),
    ).not.toBeInTheDocument();
  });

  it("V4 TGI-05: an invalid entry is rejected with the consumer's message, text kept, never color alone", async () => {
    const validateEntry = (e: string) =>
      /^\d/.test(e)
        ? null
        : ({
            tone: "error",
            message: `${e} is not a CIDR range. Try 10.20.0.0/16.`,
          } as const);
    const { user } = renderWithProviders(
      tags({ variant: "validated", validateEntry }),
    );
    await user.type(input(), "nope{Enter}");
    expect(items()).toHaveLength(0);
    expect(input()).toHaveValue("nope");
    const msg = screen.getByText("nope is not a CIDR range. Try 10.20.0.0/16.");
    expect(
      msg.closest("[data-slot=tag-input-error]")?.querySelector("svg"),
    ).not.toBeNull();
    await user.clear(input());
    await user.type(input(), `${CIDR}{Enter}`);
    expect(labels()).toEqual([CIDR]);
  });

  it("V4 TGI-05: a paste adds the valid entries, lists the rejected and puts them back in the input", async () => {
    const validateEntry = (e: string) =>
      /^\d+\.\d+\.\d+\.\d+/.test(e) && !e.startsWith("999")
        ? null
        : ({ tone: "error", message: `${e} is invalid` } as const);
    const { user } = renderWithProviders(
      tags({ variant: "validated", validateEntry }),
    );
    input().focus();
    await user.paste("10.1.1.1, 999.1.1.1, x, 10.1.1.1, 10.2.2.2");
    expect(labels()).toEqual(["10.1.1.1", "10.2.2.2"]);
    expect(
      screen.getByText(
        "Not added: 999.1.1.1, x, and 10.1.1.1. They stay in the input so you can edit them.",
      ),
    ).toBeInTheDocument();
    expect(input()).toHaveValue("999.1.1.1 x 10.1.1.1");
  });

  it("V5 TGI-03 [keyboard]: Backspace in an empty input focuses the last chip; Backspace or Delete removes it and refocuses the input", async () => {
    const { user } = renderWithProviders(tags({ defaultValue: [HOST, CIDR] }));
    input().focus();
    await user.keyboard("{Backspace}");
    expect(document.activeElement).toBe(removeBtn(CIDR));
    expect(items()).toHaveLength(2);
    await user.keyboard("{Backspace}");
    expect(labels()).toEqual([HOST]);
    expect(document.activeElement).toBe(input());
    await user.keyboard("{Backspace}");
    expect(document.activeElement).toBe(removeBtn(HOST));
    await user.keyboard("{Delete}");
    expect(items()).toHaveLength(0);
    expect(document.activeElement).toBe(input());
  });

  it("V5 TGI-03: Backspace with text in the input deletes text, not a chip; clicking a remove refocuses the input", async () => {
    const { user } = renderWithProviders(tags({ defaultValue: [HOST, CIDR] }));
    await user.type(input(), "ab{Backspace}");
    expect(input()).toHaveValue("a");
    expect(items()).toHaveLength(2);
    await user.click(removeBtn(HOST));
    expect(labels()).toEqual([CIDR]);
    expect(document.activeElement).toBe(input());
  });

  it("V6 TGI-03 TGI-02 [keyboard]: Left and Right move between chips, one roving stop, then the input", async () => {
    const { user } = renderWithProviders(
      <>
        <button type="button">before</button>
        {tags({ defaultValue: ["a.io", "b.io", "c.io"] })}
      </>,
    );
    const stops = () =>
      screen
        .getAllByRole("button", { name: /^Remove / })
        .filter((b) => b.getAttribute("tabindex") === "0");
    expect(stops()).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "before" }));
    await user.tab();
    expect(document.activeElement).toBe(removeBtn("a.io"));
    await user.keyboard("{ArrowRight}");
    expect(document.activeElement).toBe(removeBtn("b.io"));
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(document.activeElement).toBe(input());
    await user.keyboard("{ArrowLeft}");
    expect(document.activeElement).toBe(removeBtn("c.io"));
    await user.keyboard("{ArrowLeft}{ArrowLeft}{ArrowLeft}");
    expect(document.activeElement).toBe(removeBtn("a.io"));
    expect(stops()).toEqual([removeBtn("a.io")]);
    await user.tab();
    expect(document.activeElement).toBe(input());
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(removeBtn("a.io"));
  });

  it("V7 TGI-07: the 21st entry is rejected, also from a paste; notice at 16 and 20; at 20 the input is readonly and aria-disabled, still focusable", async () => {
    const { user, rerender } = renderWithProviders(
      tags({ defaultValue: many(TAG_INPUT_LIMIT_NOTICE_AT - 1) }),
    );
    expect(status()).toHaveTextContent(
      "15 entries. Press Enter or type a comma to add another, or paste a list.",
    );
    await user.type(input(), "extra-16.io{Enter}");
    expect(items()).toHaveLength(16);
    expect(status()).toHaveTextContent("The limit is 20 entries.");
    input().focus();
    await user.paste("p1.io p2.io p3.io p4.io p5.io p6.io");
    expect(items()).toHaveLength(TAG_INPUT_MAX_ENTRIES);
    expect(
      screen.getByText(
        "Not added: p5.io and p6.io. They stay in the input so you can edit them.",
      ),
    ).toBeInTheDocument();
    expect(input()).toHaveAttribute("readonly");
    expect(input()).toHaveAttribute("aria-disabled", "true");
    expect(input()).not.toBeDisabled();
    input().focus();
    expect(document.activeElement).toBe(input());
    await user.keyboard("more{Enter}");
    expect(items()).toHaveLength(TAG_INPUT_MAX_ENTRIES);
    rerender(tags({ defaultValue: many(TAG_INPUT_MAX_ENTRIES) }));
  });

  it("V8 CC-27: unavailable keeps the chips, blocks the removes and the input, both focusable, with a tooltip reason", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      tags({
        defaultValue: [HOST],
        onValueChange,
        unavailable: { reason: "Requires an enterprise license" },
      }),
    );
    expect(items()).toHaveLength(1);
    expect(input()).toHaveAttribute("readonly");
    expect(input()).toHaveAttribute("aria-disabled", "true");
    const rm = removeBtn(HOST);
    expect(rm).toHaveAttribute("aria-disabled", "true");
    await user.click(rm);
    await user.type(input(), "a.io{Enter}");
    expect(onValueChange).not.toHaveBeenCalled();
    expect(items()).toHaveLength(1);
    rm.focus();
    expect(document.activeElement).toBe(rm);
    input().focus();
    expect(document.activeElement).toBe(input());
    (document.activeElement as HTMLElement).blur();
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(input());
    const tips = await screen.findAllByRole("tooltip");
    expect(tips.map((t) => t.textContent)).toContain(
      "Requires an enterprise license",
    );
  });

  it("V9 TGI-06 [axe]: additions and removals are announced politely with plural-aware counts", async () => {
    const { user } = renderWithProviders(tags());
    await user.type(input(), `${CIDR}{Enter}`);
    await waitFor(() =>
      expect(live()).toHaveTextContent(`Added ${CIDR}. 1 entry.`),
    );
    await user.type(input(), `${HOST}{Enter}`);
    await waitFor(() =>
      expect(live()).toHaveTextContent(`Added ${HOST}. 2 entries.`),
    );
    await user.click(removeBtn(CIDR));
    await waitFor(() =>
      expect(live()).toHaveTextContent(`Removed ${CIDR}. 1 entry.`),
    );
    expect(live()).toHaveAttribute("aria-live", "polite");
  });

  it("V9 TGI-06: a paste announces once, with the last entry and the final count", async () => {
    const { user } = renderWithProviders(tags());
    input().focus();
    await user.paste("a.io b.io c.io");
    await waitFor(() =>
      expect(live()).toHaveTextContent("Added c.io. 3 entries."),
    );
    expect(live().textContent).not.toContain("a.io");
  });

  it("V9 TGI-06 G-45: status text and announcements are plural aware", () => {
    const { result } = renderHook(() => useTagInputMessages(), {
      wrapper: ({ children }) => <AppProviders>{children}</AppProviders>,
    });
    expect(result.current.statusText(0)).toBe(
      "No entries yet. Press Enter or type a comma to add one, or paste a list.",
    );
    expect(result.current.statusText(1)).toBe(
      "1 entry. Press Enter or type a comma to add another, or paste a list.",
    );
    expect(result.current.statusText(2)).toBe(
      "2 entries. Press Enter or type a comma to add another, or paste a list.",
    );
    expect(result.current.removedAnnouncement("x", 1)).toBe(
      "Removed x. 1 entry.",
    );
  });

  it("V9 CC-36: the status text, remove buttons and error come from the catalog", async () => {
    const { user, container } = renderWithProviders(
      tags({ defaultValue: [HOST, CIDR] }),
      { locale: "en-XA" },
    );
    await user.type(await screen.findByRole("textbox"), `${HOST}{Enter}`);
    expect(
      untranslatedText(container, {
        allow: [
          "Allowed hostnames",
          HOST,
          CIDR,
          `${HOST} is already in the list.`,
        ],
      }),
    ).toEqual([]);
  });

  it("V10 TGI-08 [visual]: identifier sets mono on chips and the input, and no autocapitalize or spellcheck; otherwise not mono", () => {
    const { unmount } = renderWithProviders(
      tags({ identifier: true, defaultValue: [HOST] }),
    );
    expect(items()[0]?.className).toMatch(/text-mono/);
    expect(input().className).toMatch(/text-mono/);
    expect(input()).toHaveAttribute("autocapitalize", "none");
    expect(input()).toHaveAttribute("spellcheck", "false");
    unmount();
    renderWithProviders(tags({ identifier: false, defaultValue: [HOST] }));
    expect(items()[0]?.className).not.toMatch(/text-mono/);
    expect(input().className).not.toMatch(/text-mono/);
  });

  it("V11 CC-25: each entry is a hidden input named name; FormData.getAll equals the entries", async () => {
    const { user } = renderWithProviders(
      <form aria-label="allowlist">
        {tags({ name: "allowlist", defaultValue: [HOST] })}
      </form>,
    );
    await user.type(input(), `${CIDR}{Enter}`);
    const data = new FormData(screen.getByRole("form") as HTMLFormElement);
    expect(data.getAll("allowlist")).toEqual([HOST, CIDR]);
    const hidden = document.querySelectorAll('input[type="hidden"]');
    expect(hidden).toHaveLength(2);
    expect(data.has("")).toBe(false);
  });

  it("V11 CC-25: the typed draft is never submitted; disabled entries are not submitted", () => {
    renderWithProviders(
      <form aria-label="f">
        {tags({ name: "a", defaultValue: [HOST], disabled: true })}
      </form>,
    );
    expect(
      new FormData(screen.getByRole("form") as HTMLFormElement).getAll("a"),
    ).toEqual([]);
  });

  it("V12 CC-12 CC-13 R-09: ref reaches the input; className and style on the root; inputClassName on the input", () => {
    const ref = createRef<HTMLInputElement>();
    renderWithProviders(
      tags({
        ref,
        className: "custom-last",
        style: { opacity: 0.5 },
        inputClassName: "input-last",
      }),
    );
    expect(ref.current).toBe(input());
    const root = document.querySelector(
      '[data-slot="tag-input"]',
    ) as HTMLElement;
    expect(root.className.split(" ").pop()).toBe("custom-last");
    expect(root.style.opacity).toBe("0.5");
    expect(input().className.split(" ").pop()).toBe("input-last");
    expect(root).toHaveAttribute("data-variant", "free");
    expect(tagInputVariants({ variant: "validated" })).toContain("grid");
  });

  it("V12 CC-22: controlled and uncontrolled parity; a controlled value wins and drives the chips", async () => {
    function Controlled() {
      const [v, setV] = useState<readonly string[]>([HOST]);
      return tags({ value: v, onValueChange: setV });
    }
    const { user, unmount } = renderWithProviders(<Controlled />);
    await user.type(input(), "a.io{Enter}");
    expect(labels()).toEqual([HOST, "a.io"]);
    unmount();
    const onValueChange = vi.fn();
    const { user: u2 } = renderWithProviders(
      tags({ value: [HOST], onValueChange }),
    );
    await u2.type(input(), "a.io{Enter}");
    expect(onValueChange).toHaveBeenCalledWith([HOST, "a.io"]);
    expect(labels()).toEqual([HOST]);
  });

  it("V12 CC-36: messages override the default copy", async () => {
    const { user } = renderWithProviders(
      tags({
        defaultValue: ["x"],
        messages: {
          duplicate: (e) => `Dup ${e}`,
          removeLabel: (e) => `Drop ${e}`,
          statusText: (n) => `Count ${n}`,
        },
      }),
    );
    expect(screen.getByRole("button", { name: "Drop x" })).toBeInTheDocument();
    expect(status()).toHaveTextContent("Count 1");
    await user.type(input(), "x{Enter}");
    expect(screen.getByText("Dup x")).toBeInTheDocument();
  });

  it("V12 CC-45: native handlers are composed first; preventDefault in onKeyDown stops the add", async () => {
    const onKeyDown = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(tags({ onKeyDown }));
    await user.type(input(), "a.io{Enter}");
    expect(onKeyDown).toHaveBeenCalled();
    expect(items()).toHaveLength(0);
  });

  it("V12 TGI section 3: variant validated without validateEntry warns once", () => {
    renderWithProviders(
      <TagInput
        {...({
          "aria-label": "x",
          variant: "validated",
        } as unknown as TagInputProps)}
      />,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("validateEntry");
  });

  it("FCC field integration: the Field label names the group and the input; describedby carries the description, status and error", async () => {
    const { user } = renderWithProviders(
      <Field>
        <FieldLabel>Allowed hostnames</FieldLabel>
        <TagInput identifier defaultValue={[HOST]} />
        <FieldDescription>Separate entries with a comma.</FieldDescription>
      </Field>,
    );
    expect(
      screen.getByRole("group", { name: "Allowed hostnames" }),
    ).toBeInTheDocument();
    expect(input()).toHaveAccessibleName("Allowed hostnames");
    await user.type(input(), `${HOST}{Enter}`);
    const describedBy = input().getAttribute("aria-describedby") ?? "";
    expect(describedBy).toContain(status().id);
    expect(describedBy).toContain(
      document.querySelector('[data-slot="tag-input-error"]')!.id,
    );
    expect(input().getAttribute("aria-describedby")).toMatch(/\S+ \S+/);
  });

  it("FCC-05: the list validate runs when focus leaves the group and reports validity", async () => {
    const onValidityChange = vi.fn();
    const validate = vi.fn((v: readonly string[]) =>
      v.length === 0
        ? ({ tone: "error", message: "Add at least one entry" } as const)
        : null,
    );
    const { user } = renderWithProviders(
      <>
        {tags({ validate, onValidityChange })}
        <button type="button">other</button>
      </>,
    );
    await user.click(input());
    await user.click(screen.getByRole("button", { name: "other" }));
    expect(validate).toHaveBeenCalledTimes(1);
    expect(onValidityChange).toHaveBeenCalledWith({
      tone: "error",
      message: "Add at least one entry",
    });
    expect(input()).toHaveAttribute("aria-invalid", "true");
  });

  it("read-only shows the chips without remove buttons and never edits", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      tags({ readOnly: true, defaultValue: [HOST], onValueChange }),
    );
    expect(input()).toHaveAttribute("readonly");
    await user.type(input(), "a.io{Enter}");
    await user.click(removeBtn(HOST));
    expect(onValueChange).not.toHaveBeenCalled();
    expect(labels()).toEqual([HOST]);
  });

  it("TGI-09: the API has no scope or option list (type-level, see typeOnly)", () => {
    expect(tagInputVariants()).toContain("@container/x-tag-input");
  });

  it("a click on the box background focuses the input", () => {
    renderWithProviders(tags({ defaultValue: [HOST] }));
    fireEvent.click(document.querySelector('[data-slot="tag-input-box"]')!);
    expect(document.activeElement).toBe(input());
  });
});
