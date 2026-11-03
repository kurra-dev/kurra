import { createRef, useState, type ReactNode } from "react";
import { act, fireEvent, screen } from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";

import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

const modalCount = vi.hoisted(() => ({ value: 0 }));
vi.mock("@/components/overlay-stack", async (importActual) => {
  const actual =
    await importActual<typeof import("@/components/overlay-stack")>();
  return { ...actual, useOpenModalCount: () => modalCount.value };
});

import {
  SearchField,
  SearchHighlight,
  SearchTrigger,
  foldSearchQuery,
  type SearchFieldProps,
  normalizeSearchQuery,
} from "./index";

const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => {},
};
const withKbd = (ui: ReactNode) => (
  <KbdProvider registry={registry} platform="other">
    {ui}
  </KbdProvider>
);

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
beforeEach(() => {
  resetWarnOnce();
  modalCount.value = 0;
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const box = () => screen.getByRole("searchbox", { name: "Search packages" });
type FieldProps = Partial<
  Omit<SearchFieldProps, "aria-label" | "aria-labelledby">
>;
const field = (props: FieldProps = {}) =>
  withKbd(<SearchField aria-label="Search packages" {...props} />);

// Type-only cases: never called.
export function typeOnly() {
  // @ts-expect-error a name is required (SRC-01, CC-40)
  <SearchField />;
  // @ts-expect-error disabled is forbidden (no disabled search)
  <SearchField aria-label="a" disabled />;
  // @ts-expect-error invalid is forbidden (no validation)
  <SearchField aria-label="a" invalid />;
  // @ts-expect-error type is forbidden
  <SearchField aria-label="a" type="text" />;
  <SearchField aria-label="a" variant="section" />;
}

describe("SearchField", () => {
  it("V1 SRC-01 [axe][unit] role=search wraps a named searchbox", async () => {
    const { container } = renderWithProviders(field());
    expect(screen.getByRole("search")).toBeInTheDocument();
    expect(box()).toHaveAttribute("type", "search");
    expect(await axe(container)).toHaveNoViolations();
    expect(warns).not.toHaveBeenCalled();
  });

  it("V1 SRC-01 SRC-11 [unit] warns on a second landmark and on two fields in one toolbar", () => {
    renderWithProviders(
      withKbd(
        <div data-slot="toolbar">
          <SearchField aria-label="One" />
          <SearchField aria-label="Two" />
        </div>,
      ),
    );
    const messages = warns.mock.calls.map((c) => String(c[0]));
    expect(messages.some((m) => m.includes("SRC-01"))).toBe(true);
    expect(messages.some((m) => m.includes("SRC-11"))).toBe(true);
  });

  it("V2 SRC-02 [keyboard][unit] Clear only when non-empty; activating empties, keeps focus in the input and commits at once", async () => {
    const onCommit = vi.fn();
    const onQueryChange = vi.fn();
    const { user } = renderWithProviders(
      field({ defaultQuery: "", onCommit, onQueryChange }),
    );
    expect(screen.queryByRole("button", { name: "Clear search" })).toBeNull();
    await user.type(box(), "lodash");
    await new Promise((r) => setTimeout(r, 300));
    expect(onCommit).toHaveBeenLastCalledWith("lodash");
    const clear = screen.getByRole("button", { name: "Clear search" });
    await user.tab({ shift: false });
    expect(clear).toHaveFocus();
    await user.click(clear);
    expect(box()).toHaveValue("");
    expect(box()).toHaveFocus();
    expect(onQueryChange).toHaveBeenLastCalledWith("");
    expect(onCommit).toHaveBeenLastCalledWith("");
    expect(screen.queryByRole("button", { name: "Clear search" })).toBeNull();
  });

  it("V3 SRC-03 [keyboard] Escape clears a non-empty field, a second Escape blurs; ArrowDown does nothing", async () => {
    const { user } = renderWithProviders(field({ defaultQuery: "lodash" }));
    await user.click(box());
    await user.keyboard("{ArrowDown}");
    expect(box()).toHaveValue("lodash");
    expect(box()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(box()).toHaveValue("");
    expect(box()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(box()).not.toHaveFocus();
  });

  it("V3b SRC-03 [keyboard] escapeClears={false} keeps the query and calls onEscape, with and without text", async () => {
    const onEscape = vi.fn();
    const { user } = renderWithProviders(
      field({ defaultQuery: "lodash", escapeClears: false, onEscape }),
    );
    await user.click(box());
    await user.keyboard("{Escape}");
    expect(box()).toHaveValue("lodash");
    expect(onEscape).toHaveBeenCalledTimes(1);
    await user.clear(box());
    await user.keyboard("{Escape}");
    expect(onEscape).toHaveBeenCalledTimes(2);
    expect(box()).toHaveFocus();
  });

  it("V4 SRC-04 [keyboard][unit] / focuses outside editable elements, not inside inputs, contenteditable, with a modal open or with modifiers; shortcut={false} disables", async () => {
    const { user, unmount } = renderWithProviders(
      <>
        {field()}
        <input aria-label="Other" />
        <textarea aria-label="Notes" />
        <div contentEditable suppressContentEditableWarning role="presentation">
          note
        </div>
      </>,
    );
    const press = (target: Element) => {
      const event = new KeyboardEvent("keydown", {
        key: "/",
        bubbles: true,
        cancelable: true,
      });
      target.dispatchEvent(event);
      return event;
    };
    const event = press(document.body);
    expect(box()).toHaveFocus();
    expect(event.defaultPrevented).toBe(true);
    box().blur();

    for (const target of [
      screen.getByLabelText("Other"),
      screen.getByLabelText("Notes"),
      document.querySelector("[contenteditable]")!,
    ]) {
      expect(press(target).defaultPrevented).toBe(false);
      expect(box()).not.toHaveFocus();
    }

    await user.keyboard("{Control>}/{/Control}");
    expect(box()).not.toHaveFocus();

    unmount();

    renderWithProviders(field({ shortcut: false }));
    expect(press(document.body).defaultPrevented).toBe(false);
    expect(box()).not.toHaveFocus();
    expect(box()).not.toHaveAttribute("aria-keyshortcuts");
  });

  it("V4 SRC-04 D-20 [unit] / does nothing while a modal is open", () => {
    modalCount.value = 1;
    renderWithProviders(field());
    const event = new KeyboardEvent("keydown", {
      key: "/",
      bubbles: true,
      cancelable: true,
    });
    document.body.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(false);
    expect(box()).not.toHaveFocus();
  });

  it("V5 SRC-05 [unit] filter commits 250 ms after the last change and coalesces; Enter flushes; section commits only on Enter; no validation", () => {
    vi.useFakeTimers();
    const onCommit = vi.fn();
    renderWithProviders(field({ onCommit }));
    fireEvent.change(box(), { target: { value: "l" } });
    act(() => void vi.advanceTimersByTime(200));
    fireEvent.change(box(), { target: { value: "lo" } });
    act(() => void vi.advanceTimersByTime(200));
    expect(onCommit).not.toHaveBeenCalled();
    act(() => void vi.advanceTimersByTime(60));
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(onCommit).toHaveBeenLastCalledWith("lo");

    fireEvent.change(box(), { target: { value: "lod" } });
    fireEvent.keyDown(box(), { key: "Enter" });
    expect(onCommit).toHaveBeenLastCalledWith("lod");
    act(() => void vi.advanceTimersByTime(300));
    expect(onCommit).toHaveBeenCalledTimes(2);
    expect(box()).not.toHaveAttribute("aria-invalid");
  });

  it("V5 SRC-05 [unit] section never commits while typing", () => {
    vi.useFakeTimers();
    const onCommit = vi.fn();
    renderWithProviders(field({ variant: "section", onCommit }));
    fireEvent.change(box(), { target: { value: "lodash" } });
    act(() => void vi.advanceTimersByTime(1000));
    expect(onCommit).not.toHaveBeenCalled();
    fireEvent.keyDown(box(), { key: "Enter" });
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(onCommit).toHaveBeenLastCalledWith("lodash");
    fireEvent.keyDown(box(), { key: "Enter" });
    expect(onCommit).toHaveBeenCalledTimes(1);
  });

  it("V6 SRC-05 CC-42 [unit] the spinner shows after 300 ms and stays 500 ms; the input stays editable", () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(field({ loading: true }));
    const root = () => document.querySelector('[data-slot="search-field"]')!;
    const spinner = () => root().querySelector("svg.animate-spin");
    expect(spinner()).toBeNull();
    act(() => void vi.advanceTimersByTime(299));
    expect(spinner()).toBeNull();
    act(() => void vi.advanceTimersByTime(2));
    expect(spinner()).not.toBeNull();
    expect(root()).toHaveAttribute("data-loading");
    expect(box()).toHaveAttribute("aria-busy", "true");
    fireEvent.change(box(), { target: { value: "a" } });
    expect(box()).toHaveValue("a");

    rerender(field({ loading: false }));
    act(() => void vi.advanceTimersByTime(300));
    expect(spinner()).not.toBeNull();
    act(() => void vi.advanceTimersByTime(300));
    expect(spinner()).toBeNull();
    expect(box()).not.toHaveAttribute("aria-busy");
  });

  it("V7 SRC-06 [axe][unit] resultCount is announced once per change, not on mount, plural aware, and clearing announces nothing extra", async () => {
    vi.useFakeTimers();
    const { rerender, container } = renderWithProviders(
      field({ resultCount: 42, defaultQuery: "lodash" }),
    );
    const status = () => screen.getByRole("status");
    act(() => void vi.advanceTimersByTime(300));
    expect(status()).toBeEmptyDOMElement();

    rerender(field({ resultCount: 1, defaultQuery: "lodash" }));
    act(() => void vi.advanceTimersByTime(700));
    expect(status()).toHaveTextContent("1 result");

    rerender(
      field({
        resultCount: 7,
        defaultQuery: "lodash",
        messages: { resultCount: (n) => `${n} packages` },
      }),
    );
    act(() => void vi.advanceTimersByTime(700));
    expect(status()).toHaveTextContent("7 packages");

    fireEvent.change(box(), { target: { value: "" } });
    act(() => void vi.advanceTimersByTime(700));
    expect(status()).toHaveTextContent("7 packages");
    vi.useRealTimers();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 SRC-07 [unit] controlled query renders and emits onQueryChange; no history or location call", () => {
    const push = vi.spyOn(window.history, "pushState");
    const replace = vi.spyOn(window.history, "replaceState");
    const onQueryChange = vi.fn();
    renderWithProviders(field({ query: "lodash", onQueryChange }));
    expect(box()).toHaveValue("lodash");
    fireEvent.change(box(), { target: { value: "lodash-es" } });
    expect(onQueryChange).toHaveBeenCalledWith("lodash-es");
    expect(box()).toHaveValue("lodash");
    expect(push).not.toHaveBeenCalled();
    expect(replace).not.toHaveBeenCalled();
  });

  it("V11 SRC-12 [unit] onCommit receives trimmed, collapsed text; the visible value is unchanged; unchanged commits are skipped", () => {
    vi.useFakeTimers();
    const onCommit = vi.fn();
    renderWithProviders(field({ onCommit }));
    fireEvent.change(box(), { target: { value: "  lodash   es  " } });
    act(() => void vi.advanceTimersByTime(260));
    expect(onCommit).toHaveBeenCalledWith("lodash es");
    expect(box()).toHaveValue("  lodash   es  ");
    fireEvent.change(box(), { target: { value: "lodash es" } });
    act(() => void vi.advanceTimersByTime(260));
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(foldSearchQuery("  LoDash  es")).toBe("lodash es");
    expect(normalizeSearchQuery("  a \t b  ")).toBe("a b");
  });

  it("V12 CC-12 CC-13 CC-14 CC-22 CC-36 CC-45 [unit] ref reaches the input; className and style land on the root; data mirrors; messages; FormData", () => {
    const ref = createRef<HTMLInputElement>();
    const { container } = renderWithProviders(
      withKbd(
        <form>
          <SearchField
            ref={ref}
            aria-label="Search packages"
            name="q"
            defaultQuery="lodash"
            className="custom"
            style={{ marginTop: 3 }}
            inputClassName="input-custom"
            messages={{ clearLabel: "Empty the search" }}
          />
        </form>,
      ),
    );
    expect(ref.current).toBe(box());
    const root = container.querySelector('[data-slot="search-field"]');
    expect(root).toHaveClass("custom");
    expect(root).toHaveStyle({ marginTop: "3px" });
    expect(root).toHaveAttribute("data-variant", "filter");
    expect(box()).toHaveClass("input-custom");
    expect(box()).toHaveAttribute("aria-keyshortcuts", "/");
    expect(
      screen.getByRole("button", { name: "Empty the search" }),
    ).toBeInTheDocument();
    const data = new FormData(container.querySelector("form")!);
    expect(data.get("q")).toBe("lodash");
  });

  it("V12 CC-22 [unit] controlled and uncontrolled behave the same", () => {
    function Controlled({ onCommit }: { onCommit: (q: string) => void }) {
      const [q, setQ] = useState("");
      return withKbd(
        <SearchField
          aria-label="Search packages"
          query={q}
          onQueryChange={setQ}
          onCommit={onCommit}
          variant="section"
        />,
      );
    }
    for (const ui of [
      (c: (q: string) => void) => field({ variant: "section", onCommit: c }),
      (c: (q: string) => void) => <Controlled onCommit={c} />,
    ]) {
      const onCommit = vi.fn();
      const { unmount } = renderWithProviders(ui(onCommit));
      fireEvent.change(box(), { target: { value: "abc" } });
      expect(box()).toHaveValue("abc");
      fireEvent.keyDown(box(), { key: "Enter" });
      expect(onCommit).toHaveBeenCalledWith("abc");
      unmount();
    }
  });

  it("SRC-04 [unit] the input carries aria-keyshortcuts while the hint shows, hides when filled", () => {
    renderWithProviders(field());
    expect(document.querySelector('[data-slot="kbd"]')).not.toBeNull();
    fireEvent.change(box(), { target: { value: "x" } });
    expect(document.querySelector('[data-slot="kbd"]')).toBeNull();
    expect(box()).toHaveAttribute("aria-keyshortcuts", "/");
  });

  it("R-04 the field never registers the command palette chord", async () => {
    const { user } = renderWithProviders(field());
    await user.keyboard("{Control>}k{/Control}");
    expect(box()).not.toHaveFocus();
    await user.keyboard("{Meta>}k{/Meta}");
    expect(box()).not.toHaveFocus();
  });
});

describe("SearchTrigger", () => {
  it("V9 SRC-08 [axe][unit] a button named Search with the / hint and aria-keyshortcuts", async () => {
    const onClick = vi.fn();
    const { container, user } = renderWithProviders(
      withKbd(<SearchTrigger onClick={onClick} />),
    );
    const button = screen.getByRole("button", { name: /^Search/ });
    expect(button).toHaveAttribute("data-slot", "search-trigger");
    expect(button).toHaveAttribute("data-variant", "trigger");
    expect(button).toHaveAttribute("type", "button");
    expect(button).toHaveAttribute("aria-keyshortcuts", "/");
    expect(button.querySelector('[data-slot="kbd-key"]')).toHaveTextContent(
      "/",
    );
    await user.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-12 CC-36 [unit] ref reaches the button; messages override the label", () => {
    const ref = createRef<HTMLButtonElement>();
    renderWithProviders(
      withKbd(<SearchTrigger ref={ref} messages={{ triggerLabel: "Find" }} />),
    );
    expect(ref.current).toBe(screen.getByRole("button", { name: /^Find/ }));
  });
});

describe("SearchHighlight", () => {
  it("V10 SRC-09 [unit] wraps each case-insensitive term in a mark and keeps the text", () => {
    const { container } = renderWithProviders(
      <p>
        <SearchHighlight text="Lodash-es and lodash.debounce" query="LODASH" />
      </p>,
    );
    const marks = container.querySelectorAll(
      'mark[data-slot="search-highlight"]',
    );
    expect(marks).toHaveLength(2);
    expect(marks[0]).toHaveTextContent("Lodash");
    expect(container.querySelector("p")).toHaveTextContent(
      "Lodash-es and lodash.debounce",
    );
  });

  it("V10 SRC-09 [unit] several terms, regex characters and an empty query are safe", () => {
    const { container } = renderWithProviders(
      <>
        <p data-testid="a">
          <SearchHighlight text="a.b (c) a" query="a. (c)" />
        </p>
        <p data-testid="b">
          <SearchHighlight text="plain" query="   " />
        </p>
      </>,
    );
    expect(container.querySelectorAll("mark")).toHaveLength(2);
    expect(
      container.querySelectorAll("p")[1]?.querySelector("mark"),
    ).toBeNull();
    expect(container.querySelectorAll("p")[1]).toHaveTextContent("plain");
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      withKbd(
        <>
          <SearchField aria-label="Fixture field" defaultQuery="lodash" />
          <SearchTrigger />
        </>,
      ),
      { locale: "en-XA" },
    );
    await screen.findByRole("search");
    expect(untranslatedText(container, { allow: ["Fixture field"] })).toEqual(
      [],
    );
  });
});
