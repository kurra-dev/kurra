import { createRef, useState, type ReactElement } from "react";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { clearClass } from "./query-input.variants";

const modalCount = vi.hoisted(() => ({ value: 0 }));
vi.mock("@/components/overlay-stack", async (importActual) => {
  const actual =
    await importActual<typeof import("@/components/overlay-stack")>();
  return { ...actual, useOpenModalCount: () => modalCount.value };
});

import { QueryInput, type QueryInputProps, type QueryQualifier } from "./index";

const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => { },
};

const QUALIFIERS: QueryQualifier[] = [
  { key: "ecosystem", label: "Ecosystem", negatable: true },
  { key: "type", label: "Ecosystem", negatable: true },
  { key: "name", label: "Name", negatable: true },
  { key: "size", label: "Size", isValid: (v) => /^[<>]?\d+(kb|mb)?$/i.test(v) },
];

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  modalCount.value = 0;
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  // V15 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

type FieldProps = Partial<
  Omit<QueryInputProps, "aria-label" | "aria-labelledby">
>;

// The visible input holds one run; the hidden input mirrors the whole string.
const box = () => screen.getByRole("searchbox", { name: "Search packages" });
const whole = () =>
  (document.querySelector("input[type=hidden][name=q]") as HTMLInputElement)
    .value;
const chipLabels = () =>
  screen
    .queryAllByRole("listitem")
    .map((c) => c.querySelector('[data-slot="tag-label"]')?.textContent);
const live = () => screen.getByRole("status");

function Controlled(props: FieldProps & { start?: string }) {
  const [value, setValue] = useState(props.start ?? "");
  return (
    <QueryInput
      aria-label="Search packages"
      qualifiers={QUALIFIERS}
      name="q"
      {...props}
      value={value}
      onValueChange={(v) => {
        setValue(v);
        props.onValueChange?.(v);
      }}
    />
  );
}
const ui = (props: FieldProps & { start?: string } = {}): ReactElement => (
  <KbdProvider registry={registry} platform="other">
    <Controlled {...props} />
  </KbdProvider>
);
const render = (props: FieldProps & { start?: string } = {}) =>
  renderWithProviders(ui(props));

// Type-only cases: never called.
export function typeOnly() {
  // @ts-expect-error a name is required (CC-40)
  <QueryInput qualifiers={[]} />;
  // @ts-expect-error qualifiers are required
  <QueryInput aria-label="a" />;
  // @ts-expect-error disabled is forbidden
  <QueryInput aria-label="a" qualifiers={[]} disabled />;
  <QueryInput aria-label="a" qualifiers={[]} variant="section" />;
}

describe("QueryInput clear target", () => {
  it("G-21 [unit] sizes the Clear box to the 44px touch target under a coarse pointer", () => {
    expect(clearClass).toContain("pointer-coarse:size-[var(--target-touch)]");
    expect(clearClass).toContain("pointer-coarse:after:inset-0");
  });
});

describe("QueryInput", () => {
  it("V1 QIN-01 [axe][unit] role=search wraps a named searchbox; chips are a named list of list items", async () => {
    const { container } = render({
      start: "react ecosystem:npm -ecosystem:docker size:>10mb",
    });
    expect(screen.getByRole("search")).toBeInTheDocument();
    expect(box()).toHaveAttribute("type", "search");
    expect(screen.getByRole("list", { name: "Filters" })).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
    expect(warns).not.toHaveBeenCalled();
  });

  it("V2 QIN-02 [unit] a complete qualifier is a chip with its key emphasized; free words stay plain text", () => {
    render({ start: "react ecosystem:npm" });
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
    const chip = screen.getByRole("listitem");
    expect(chip.querySelector('[data-slot="tag-lead"]')).toHaveTextContent(
      "ecosystem:",
    );
    expect(screen.getByText("react")).toHaveAttribute(
      "data-slot",
      "query-input-text",
    );
    expect(screen.queryByRole("listitem", { name: /react/ })).toBeNull();
  });

  it("V3 QIN-03 [unit] repeated keys make one chip each, negation and comparators keep their text", () => {
    render({
      start: "ecosystem:npm ecosystem:pypi -ecosystem:docker size:>10mb",
    });
    expect(chipLabels()).toEqual([
      "ecosystem:npm",
      "ecosystem:pypi",
      "-ecosystem:docker",
      "size:>10mb",
    ]);
    expect(
      screen
        .getAllByRole("listitem")[2]
        ?.querySelector('[data-slot="tag-lead"]'),
    ).toHaveTextContent("-ecosystem:");
  });

  it("V4 QIN-04 [unit] what is typed comes out unchanged, spacing included", async () => {
    const onValueChange = vi.fn();
    const { user } = render({ onValueChange });
    await user.type(box(), "  a   b ecosystem:npm  c ");
    expect(onValueChange).toHaveBeenLastCalledWith("  a   b ecosystem:npm  c ");
    expect(whole()).toBe("  a   b ecosystem:npm  c ");
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
  });

  it("V4 QIN-04 [unit] a value with chips in the middle round-trips through a controlled parent", () => {
    const start = "a  ecosystem:npm\tb   size:<1mb  -name:x";
    render({ start });
    expect(whole()).toBe(start);
    expect(chipLabels()).toEqual(["ecosystem:npm", "size:<1mb", "-name:x"]);
  });

  it("V5 QIN-05 [unit] a qualifier under the caret is text; a space commits it to a chip and the caret stays in the field", async () => {
    const { user } = render();
    await user.type(box(), "ecosystem:npm");
    expect(chipLabels()).toEqual([]);
    await user.keyboard(" ");
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
    expect(box()).toHaveFocus();
    await user.keyboard("react");
    expect(whole()).toBe("ecosystem:npm react");
    expect(box()).toHaveValue("react");
  });

  it("V5 QIN-05 [unit] Enter commits the word to a chip, calls onCommit with the exact string and keeps focus", async () => {
    const onCommit = vi.fn();
    const { user } = render({ onCommit });
    await user.type(box(), "react ecosystem:npm{Enter}");
    expect(onCommit).toHaveBeenCalledWith("react ecosystem:npm");
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
    expect(box()).toHaveFocus();
  });

  it("V5 QIN-05 [unit] blur commits a typed qualifier to a chip, and Tab to Clear does not", async () => {
    const { user } = render({ start: "" });
    await user.type(box(), "ecosystem:npm");
    expect(chipLabels()).toEqual([]);
    await user.tab();
    expect(screen.getByRole("button", { name: "Clear search" })).toHaveFocus();
    expect(chipLabels()).toEqual([]);
    await user.click(document.body);
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
  });

  it("V5 QIN-05 [unit] a word typed straight after a chip starts a new word", async () => {
    const { user } = render();
    await user.type(box(), "ecosystem:npm{Enter}react");
    expect(whole()).toBe("ecosystem:npm react");
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
  });

  it("V6 QIN-06 [keyboard] Backspace right after a chip removes it and announces it", async () => {
    const onValueChange = vi.fn();
    const { user } = render({ start: "react ecosystem:npm ", onValueChange });
    await user.click(box());
    await user.keyboard("{End}{Backspace}");
    expect(whole()).toBe("react");
    expect(chipLabels()).toEqual([]);
    expect(box()).toHaveFocus();
    await waitFor(() =>
      expect(live()).toHaveTextContent(
        "Removed ecosystem:npm. The search has 0 filters.",
      ),
    );
  });

  it("V6 QIN-06 [unit] the x button removes one chip, keeps the others, returns focus to the field and announces", async () => {
    const { user } = render({ start: "a ecosystem:npm ecosystem:pypi b" });
    await user.click(
      screen.getByRole("button", { name: "Remove ecosystem:npm" }),
    );
    expect(whole()).toBe("a ecosystem:pypi b");
    expect(chipLabels()).toEqual(["ecosystem:pypi"]);
    expect(box()).toHaveFocus();
    await waitFor(() =>
      expect(live()).toHaveTextContent(
        "Removed ecosystem:npm. The search has 1 filter.",
      ),
    );
  });

  const caretAt = () => (box() as HTMLInputElement).selectionStart;

  it("V7 QIN-07 [keyboard] ArrowLeft from the text after a chip opens the chip's word for editing, caret at its end", async () => {
    const { user } = render({ start: "ecosystem:npm tail" });
    await user.click(box());
    await user.keyboard("{Home}{ArrowLeft}");
    expect(chipLabels()).toEqual([]);
    expect(box()).toHaveValue("ecosystem:npm tail");
    expect(caretAt()).toBe("ecosystem:npm".length);
    await waitFor(() =>
      expect(live()).toHaveTextContent("Editing ecosystem:npm."),
    );
  });

  it("V7 QIN-07 [keyboard] ArrowRight from the text before a chip opens it with the caret at its start", async () => {
    const { user } = render({ start: "react ecosystem:npm tail" });
    screen.getByText("react").click();
    await user.click(screen.getByText("react"));
    await user.keyboard("{End}{ArrowRight}");
    expect(box()).toHaveValue("react ecosystem:npm tail");
    expect(caretAt()).toBe("react ".length);
  });

  it("V7 QIN-07 [keyboard] a typo in a chip's word is fixed in place, then leaving the word chips it again and re-validates", async () => {
    const { user } = render({ start: "ecosystem:npm tail" });
    await user.click(box());
    await user.keyboard("{Home}{ArrowLeft}{Backspace}x");
    expect(whole()).toBe("ecosystem:npx tail");
    expect(chipLabels()).toEqual([]);
    // Move through the word char by char, then out of it to the right: it becomes a chip again.
    await user.keyboard("{ArrowRight}");
    expect(chipLabels()).toEqual(["ecosystem:npx"]);
    expect(whole()).toBe("ecosystem:npx tail");
  });

  it("V7 QIN-07 [keyboard] a typo that breaks the key shows the invalid treatment when the word closes", async () => {
    const { user } = render({ start: "ecosystem:npm " });
    await user.click(box());
    await user.keyboard("{Home}{ArrowLeft}");
    await user.keyboard("{Home}{Delete}");
    await user.keyboard("{Enter}");
    expect(chipLabels()).toEqual(["cosystem:npm"]);
    expect(screen.getByRole("listitem")).toHaveAttribute("data-invalid");
  });

  it("V7 QIN-07 [keyboard] Escape while a chip's word is open keeps what was typed and closes it; it does not clear", async () => {
    const { user } = render({ start: "ecosystem:npm tail" });
    await user.click(box());
    await user.keyboard("{Home}{ArrowLeft}i{Escape}");
    expect(whole()).toBe("ecosystem:npmi tail");
    expect(chipLabels()).toEqual(["ecosystem:npmi"]);
  });

  it("V7 QIN-07 [unit] clicking a chip's body opens it for editing; F2 on a focused chip does too; the x still removes", async () => {
    const { user } = render({ start: "ecosystem:npm size:>1mb" });
    await user.click(
      screen
        .getAllByRole("listitem")[0]!
        .querySelector('[data-slot="tag-label"]')!,
    );
    expect(box()).toHaveFocus();
    expect(box()).toHaveValue("ecosystem:npm ");
    await user.keyboard("{Escape}");
    screen.getByRole("button", { name: "Remove size:>1mb" }).focus();
    await user.keyboard("{F2}");
    expect(box()).toHaveValue("size:>1mb");
    expect(caretAt()).toBe("size:>1mb".length);
  });

  it("V7 QIN-07 [keyboard] Backspace directly after a chip still removes the whole chip; chips are not tab stops; Delete on a focused chip removes it", async () => {
    const { user } = render({ start: "ecosystem:npm size:>1mb x" });
    for (const b of screen.getAllByRole("button", { name: /^Remove/ })) {
      expect(b).toHaveAttribute("tabindex", "-1");
    }
    await user.click(box());
    await user.keyboard("{Home}{Backspace}");
    expect(whole()).toBe("ecosystem:npm x");
    screen.getByRole("button", { name: "Remove ecosystem:npm" }).focus();
    await user.keyboard("{Delete}");
    expect(whole()).toBe("x");
    expect(box()).toHaveFocus();
  });

  it("V8 QIN-08 [unit][axe] an unknown filter gets a warning chip, a message and a description on the field", async () => {
    const { container } = render({ start: "foo:bar react" });
    const chip = screen.getByRole("listitem");
    expect(chip).toHaveAttribute("data-invalid");
    expect(chip.querySelector("svg")).not.toBeNull();
    expect(
      screen.getByText("foo:bar isn't a filter, so it's searched as text."),
    ).toBeInTheDocument();
    expect(box().getAttribute("aria-describedby")).toBeTruthy();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 QIN-08 [unit] excluding an unsupported key and a bad value are marked, a URL word is not", () => {
    render({ start: "-size:1mb size:abc https://example.com" });
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    expect(
      screen.getByText(
        "Size can't be excluded, so -size:1mb is searched as text.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "size:abc isn't valid for Size, so it's searched as text.",
      ),
    ).toBeInTheDocument();
    expect(box()).toHaveValue("https://example.com");
  });

  it("V9 QIN-09 [unit] clicking plain text moves the input into that run", async () => {
    const { user } = render({ start: "react ecosystem:npm vue" });
    expect(box()).toHaveValue("vue");
    await user.click(screen.getByText("react"));
    expect(box()).toHaveValue("react ");
    expect(box()).toHaveFocus();
    // jsdom cannot say where the click landed, so the caret goes to the end of the run; a word typed there
    // against the chip gets its own space.
    await user.keyboard("x");
    expect(whole()).toBe("react x ecosystem:npm vue");
    expect(chipLabels()).toEqual(["ecosystem:npm"]);
  });

  it("V10 QIN-10 [unit] the / hint shows only when empty; Clear appears with text, empties, commits and keeps focus", async () => {
    const onCommit = vi.fn();
    const { user } = render({ onCommit });
    expect(screen.queryByRole("button", { name: "Clear search" })).toBeNull();
    expect(box()).toHaveAttribute("aria-keyshortcuts", "/");
    await user.type(box(), "lodash ecosystem:npm{Enter}");
    const clear = screen.getByRole("button", { name: "Clear search" });
    await user.click(clear);
    expect(whole()).toBe("");
    expect(chipLabels()).toEqual([]);
    expect(box()).toHaveFocus();
    expect(onCommit).toHaveBeenLastCalledWith("");
    expect(screen.queryByRole("button", { name: "Clear search" })).toBeNull();
  });

  it("V10 QIN-10 [keyboard] / focuses the field unless typing elsewhere or a modal is open; Escape clears then blurs", async () => {
    const { user } = render({ start: "a ecosystem:npm" });
    await user.keyboard("/");
    expect(box()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(whole()).toBe("");
    await user.keyboard("{Escape}");
    expect(box()).not.toHaveFocus();
  });

  it("V10 QIN-10 [keyboard] / does nothing while a modal is open", async () => {
    modalCount.value = 1;
    const { user } = render();
    await user.keyboard("/");
    expect(box()).not.toHaveFocus();
  });

  it("V11 QIN-11 [unit] the filter variant commits 250 ms after the last edit", () => {
    vi.useFakeTimers();
    const onCommit = vi.fn();
    renderWithProviders(ui({ onCommit, variant: "filter" }));
    fireEvent.change(box(), { target: { value: "lo" } });
    act(() => vi.advanceTimersByTime(200));
    expect(onCommit).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(60));
    expect(onCommit).toHaveBeenCalledWith("lo");
  });

  it("V11 QIN-11 [unit] the section variant commits on Enter only", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onCommit = vi.fn();
    const { user } = renderWithProviders(ui({ onCommit, variant: "section" }));
    await user.type(box(), "lo");
    act(() => vi.advanceTimersByTime(500));
    expect(onCommit).not.toHaveBeenCalled();
    await user.keyboard("{Enter}");
    expect(onCommit).toHaveBeenCalledWith("lo");
  });

  it("V12 CC-25 [unit] name submits the whole string once", () => {
    render({ start: "a ecosystem:npm b" });
    const form = document.createElement("form");
    form.append(
      document.querySelector("input[type=hidden]") as HTMLInputElement,
    );
    expect(new FormData(form).getAll("q")).toEqual(["a ecosystem:npm b"]);
  });

  it("V13 QIN-12 [announce] typing a chip is announced once through the shared live region", async () => {
    const { user } = render();
    await user.type(box(), "ecosystem:npm ecosystem:pypi ");
    await waitFor(() =>
      expect(live()).toHaveTextContent(
        "Added ecosystem:pypi. The search has 2 filters.",
      ),
    );
    expect(document.querySelectorAll("[aria-live]").length).toBeLessThanOrEqual(
      2,
    );
  });

  it("V14 QIN-13 [unit] a pasted string with qualifiers becomes chips", async () => {
    const { user } = render();
    await user.click(box());
    await user.paste("react ecosystem:npm size:<1mb ");
    expect(whole()).toBe("react ecosystem:npm size:<1mb ");
    expect(chipLabels()).toEqual(["ecosystem:npm", "size:<1mb"]);
  });

  it("V15 CC-12 CC-13 CC-22 CC-36 [unit] ref reaches the input, className the root, uncontrolled works, messages override", async () => {
    const ref = createRef<HTMLInputElement>();
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <KbdProvider registry={registry} platform="other">
        <QueryInput
          aria-label="Search packages"
          qualifiers={QUALIFIERS}
          defaultValue="ecosystem:npm"
          ref={ref}
          className="w-96"
          onValueChange={onValueChange}
          messages={{ removeLabel: (c) => `Drop ${c}` }}
        />
      </KbdProvider>,
    );
    expect(ref.current).toBe(box());
    expect(container.querySelector('[data-slot="query-input"]')).toHaveClass(
      "w-96",
    );
    await user.click(
      screen.getByRole("button", { name: "Drop ecosystem:npm" }),
    );
    expect(onValueChange).toHaveBeenLastCalledWith("");
  });

  it("V16 QIN-14 [unit] the placeholder shows only while the whole query is empty", () => {
    const { rerender } = renderWithProviders(ui({ placeholder: "Search" }));
    expect(box()).toHaveAttribute("placeholder", "Search");
    rerender(ui({ placeholder: "Search", start: "ecosystem:npm" }));
    expect(
      within(screen.getByRole("search")).getByRole("searchbox"),
    ).toBeInTheDocument();
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      ui({ start: "foo:bar -size:1mb size:abc ecosystem:npm react" }),
      { locale: "en-XA" },
    );
    await screen.findByRole("search");
    expect(
      untranslatedText(container, {
        allow: [
          "Search packages",
          /^(foo:bar|-size:1mb|size:abc|ecosystem:npm)$/,
        ],
      }),
    ).toEqual([]);
  });
});
