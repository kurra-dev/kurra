import { createRef, useState, type ReactElement, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import { Field, FieldLabel } from "@/components/field";
import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  MultiSelect,
  multiSelectVariants,
  type MultiSelectOption,
  type MultiSelectProps,
} from "./index";

// Popup cases drive a real popper with several user events: allow for a loaded machine.
vi.setConfig({ testTimeout: 30_000 });

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let media: ReturnType<typeof mockMatchMedia> | undefined;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  vi.useRealTimers();
  cleanup();
  await new Promise((resolve) => setTimeout(resolve, 5));
  media?.restore();
  media = undefined;
  // V18 [CC-45]: no console.error during any case.
  expect(errors.mock.calls).toEqual([]);
  errors.mockRestore();
  warns.mockRestore();
});

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const g = (group: string, ...names: string[]): MultiSelectOption[] =>
  names.map((n) => ({ value: n, label: n, group, mono: true }));
const SCOPES: MultiSelectOption[] = [
  ...g("Upstreams", "upstreams:read", "upstreams:write"),
  ...g("Governance", "governance:read", "governance:write"),
  ...g("Packages", "packages:read", "packages:write"),
  ...g("Tokens", "tokens:read", "tokens:write"),
];
const FLAT: MultiSelectOption[] = Array.from({ length: 8 }, (_, i) => ({
  value: `v${i}`,
  label: `Value ${i}`,
}));

type Props = Partial<MultiSelectProps> & { options?: MultiSelectOption[] };
function Scopes({ options = SCOPES, ...rest }: Props) {
  return (
    <MultiSelect
      aria-label="Scopes"
      options={options}
      placeholder="Select scopes"
      {...(rest as object)}
    />
  );
}

const trigger = () => screen.getByRole("combobox", { name: "Scopes" });
const search = () => screen.getByRole("searchbox");
const optionEls = () => screen.queryAllByRole("option");
const optionNames = () => optionEls().map((o) => o.textContent);
const removeButton = (name: string) =>
  screen.getByRole("button", { name: `Remove ${name}` });

type User = ReturnType<typeof renderWithProviders>["user"];
async function open(user: User) {
  await user.click(trigger());
  await screen.findByRole("searchbox");
}
const option = (name: string) => screen.getByRole("option", { name });

function withAnnounce(
  spy: (message: string, options?: object) => void,
  ui: ReactNode,
) {
  return (
    <AnnounceContext.Provider value={spy as never}>
      {ui}
    </AnnounceContext.Provider>
  );
}

describe("MultiSelect display summary", () => {
  const show = (value: string[]) =>
    renderWithProviders(
      <Scopes
        options={FLAT}
        display="summary"
        placeholder="Any"
        defaultValue={value}
      />,
    );

  it("shows the placeholder when empty, the label for one and N selected for several, never chips", () => {
    const { unmount } = show([]);
    expect(trigger()).toHaveTextContent("Any");
    expect(trigger()).not.toHaveAttribute("title");
    unmount();
    const one = show(["v1"]);
    expect(trigger()).toHaveTextContent("Value 1");
    one.unmount();
    show(["v1", "v2", "v3", "v4", "v5", "v6"]);
    expect(trigger()).toHaveTextContent("6 selected");
    expect(trigger()).toHaveAttribute(
      "title",
      "Value 1, Value 2, Value 3, Value 4, Value 5, and Value 6",
    );
    expect(
      document.querySelector('[data-slot="multi-select-chips"]'),
    ).toBeNull();
    expect(
      document.querySelector('[data-slot="multi-select-overflow"]'),
    ).toBeNull();
  });

  it("keeps the selection checked in the popup", async () => {
    const { user } = show(["v1", "v2"]);
    await user.click(trigger());
    expect(screen.getByRole("option", { name: "Value 1" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("the default display still renders chips", () => {
    renderWithProviders(<Scopes options={FLAT} defaultValue={["v1", "v2"]} />);
    expect(
      document.querySelector('[data-slot="multi-select-chips"]'),
    ).not.toBeNull();
  });
});

describe("MultiSelect", () => {
  it("V1 [CC-12] ref reaches the root div and triggerRef the trigger button", () => {
    const ref = createRef<HTMLDivElement>();
    const triggerRef = createRef<HTMLButtonElement>();
    const { container } = renderWithProviders(
      <Scopes ref={ref} triggerRef={triggerRef} />,
    );
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toBe(
      container.querySelector("[data-slot=multi-select]"),
    );
    expect(triggerRef.current).toBeInstanceOf(HTMLButtonElement);
    expect(triggerRef.current).toBe(trigger());
  });

  it("V2 [CC-13, CC-14] className is merged last and style lands on the root", () => {
    const { container } = renderWithProviders(
      <Scopes className="max-w-xs w-40" style={{ marginTop: 3 }} />,
    );
    const root = container.querySelector<HTMLElement>(
      "[data-slot=multi-select]",
    )!;
    expect(root.className).toContain("@container/x-multi-select");
    expect(root.className).toContain("max-w-xs");
    expect(root.className).toContain("w-40");
    expect(root.className).not.toContain("w-full");
    expect(root.style.marginTop).toBe("3px");
    expect(multiSelectVariants()).toContain("w-full");
  });

  it("V3 [CC-20] data-variant mirrors variant and defaults to form", () => {
    const { container, rerender } = renderWithProviders(<Scopes />);
    const root = () =>
      container.querySelector<HTMLElement>("[data-slot=multi-select]")!;
    expect(root().dataset.variant).toBe("form");
    rerender(<Scopes variant="filter" />);
    expect(root().dataset.variant).toBe("filter");
  });

  it.each(["form", "filter"] as const)(
    "V4 [CC-22] controlled and uncontrolled callers get the same calls (%s)",
    async (variant) => {
      const uncontrolled = vi.fn();
      const controlled = vi.fn();
      const a = renderWithProviders(
        <Scopes variant={variant} onValueChange={uncontrolled} />,
      );
      await open(a.user);
      await a.user.click(option("upstreams:write"));
      await a.user.click(option("upstreams:read"));
      await a.user.keyboard("{Escape}");
      a.unmount();
      function Controlled() {
        const [v, setV] = useState<readonly string[]>([]);
        return (
          <Scopes
            variant={variant}
            value={v}
            onValueChange={(next) => {
              controlled(next);
              setV(next);
            }}
          />
        );
      }
      const b = renderWithProviders(<Controlled />);
      await open(b.user);
      await b.user.click(option("upstreams:write"));
      await b.user.click(option("upstreams:read"));
      await b.user.keyboard("{Escape}");
      expect(controlled.mock.calls).toEqual(uncontrolled.mock.calls);
      expect(uncontrolled.mock.calls.at(-1)).toEqual([
        ["upstreams:read", "upstreams:write"],
      ]);
    },
  );

  it("V4 [CC-22] open and query follow both forms and never call back on prop change", async () => {
    const onOpenChange = vi.fn();
    const onQueryChange = vi.fn();
    const onValueChange = vi.fn();
    const { rerender, user } = renderWithProviders(
      <Scopes
        open={false}
        query=""
        value={[]}
        onOpenChange={onOpenChange}
        onQueryChange={onQueryChange}
        onValueChange={onValueChange}
      />,
    );
    rerender(
      <Scopes
        open
        query="tok"
        value={["tokens:read"]}
        onOpenChange={onOpenChange}
        onQueryChange={onQueryChange}
        onValueChange={onValueChange}
      />,
    );
    await screen.findByRole("searchbox");
    expect(search()).toHaveValue("tok");
    expect(optionNames()).toEqual(["tokens:read", "tokens:write"]);
    expect(onValueChange).not.toHaveBeenCalled();
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.type(search(), "e");
    expect(onQueryChange).toHaveBeenLastCalledWith("toke");
  });

  it("V5 [MSL-01] warns for 6 or 51 options and not for 7 to 50", () => {
    renderWithProviders(<Scopes options={SCOPES.slice(0, 6)} />);
    expect(warned("MSL-01")).toBe(true);
    cleanup();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <Scopes
        options={Array.from({ length: 51 }, (_, i) => ({
          value: `o${i}`,
          label: `o${i}`,
        }))}
      />,
    );
    expect(warned("MSL-01")).toBe(true);
    cleanup();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(<Scopes options={SCOPES.slice(0, 7)} />);
    expect(warned("MSL-01")).toBe(false);
    cleanup();
    renderWithProviders(<Scopes />);
    expect(warned("MSL-01")).toBe(false);
  });

  it("V6 [CC-43] loading rows show after 300 ms and stay at least 500 ms", async () => {
    vi.useFakeTimers();
    const tick = (ms: number) =>
      act(async () => {
        await vi.advanceTimersByTimeAsync(ms);
      });
    const rows = () => document.querySelector("[data-slot=skeleton-list-rows]");
    const { rerender } = renderWithProviders(
      <Scopes status="loading" defaultOpen />,
    );
    await tick(0);
    expect(screen.getByRole("searchbox")).toBeInTheDocument();
    expect(rows()).toBeNull();
    await tick(250);
    expect(rows()).toBeNull();
    await tick(100);
    expect(rows()).not.toBeNull();
    expect(screen.getByRole("listbox")).toHaveAttribute("aria-busy", "true");
    // Data arrives at once: the rows stay until 500 ms after they showed.
    rerender(<Scopes status="ready" defaultOpen />);
    await tick(300);
    expect(rows()).not.toBeNull();
    await tick(300);
    expect(rows()).toBeNull();
    expect(optionEls().length).toBeGreaterThan(0);
  });

  it("V7 [MSL-02, MSL-05] roles of 9.1; the popup opens with the search focused and stays open while toggling", async () => {
    const { user } = renderWithProviders(
      <Scopes defaultValue={["tokens:read"]} />,
    );
    expect(trigger()).toHaveAttribute("aria-haspopup", "listbox");
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    await open(user);
    expect(trigger()).toHaveAttribute("aria-expanded", "true");
    expect(trigger()).toHaveAttribute(
      "aria-controls",
      screen.getByRole("listbox").id,
    );
    expect(search()).toHaveFocus();
    expect(search()).toHaveAccessibleName("Search options");
    const list = screen.getByRole("listbox");
    expect(list).toHaveAttribute("aria-multiselectable", "true");
    expect(optionEls()).toHaveLength(8);
    expect(option("tokens:read")).toHaveAttribute("aria-selected", "true");
    expect(option("tokens:write")).toHaveAttribute("aria-selected", "false");
    await user.click(option("tokens:write"));
    await user.click(option("upstreams:read"));
    expect(screen.getByRole("searchbox")).toBeInTheDocument();
    expect(trigger()).toHaveAttribute("aria-expanded", "true");
    expect(option("tokens:write")).toHaveAttribute("aria-selected", "true");
  });

  it("V8 [MSL-05] key map: open, move, toggle, Escape and Tab return to the trigger", async () => {
    const { user } = renderWithProviders(<Scopes />);
    trigger().focus();
    await user.keyboard("{ArrowDown}");
    await screen.findByRole("searchbox");
    expect(search()).toHaveFocus();
    const first = optionEls()[0]!;
    expect(search()).toHaveAttribute("aria-activedescendant", first.id);
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(search()).toHaveAttribute(
      "aria-activedescendant",
      optionEls()[2]!.id,
    );
    expect(optionEls()[2]).toHaveAttribute("data-highlighted");
    await user.keyboard("{ArrowUp}");
    expect(search()).toHaveAttribute(
      "aria-activedescendant",
      optionEls()[1]!.id,
    );
    await user.keyboard("{Enter}");
    expect(optionEls()[1]).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("searchbox")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("searchbox")).toBeNull());
    expect(trigger()).toHaveFocus();
    await user.keyboard("{Enter}");
    await screen.findByRole("searchbox");
    await user.keyboard("{Tab}");
    await waitFor(() => expect(screen.queryByRole("searchbox")).toBeNull());
    expect(trigger()).toHaveFocus();
    await user.keyboard(" ");
    await screen.findByRole("searchbox");
  });

  it("V8 [MSL-05] Space in the search is text and never toggles", async () => {
    const { user } = renderWithProviders(<Scopes />);
    await open(user);
    await user.type(search(), "up write");
    expect(search()).toHaveValue("up write");
    expect(optionNames()).toEqual([]);
    expect(screen.getByText("No results for “up write”")).toBeInTheDocument();
  });

  it("V9 [MSL-04] remove buttons are named; the first Backspace in an empty search only focuses the last chip", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        defaultValue={["upstreams:read", "upstreams:write"]}
        onValueChange={onValueChange}
      />,
    );
    expect(removeButton("upstreams:write")).toBeInTheDocument();
    await open(user);
    await user.keyboard("{Backspace}");
    expect(onValueChange).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.queryByRole("searchbox")).toBeNull());
    expect(removeButton("upstreams:write")).toHaveFocus();
    expect(
      screen.getByRole("button", { name: "Remove upstreams:read" }),
    ).toBeInTheDocument();
    await user.keyboard("{Backspace}");
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenCalledWith(["upstreams:read"]);
    await waitFor(() => expect(removeButton("upstreams:read")).toHaveFocus());
    await user.keyboard("{Delete}");
    expect(onValueChange).toHaveBeenLastCalledWith([]);
    await waitFor(() => expect(trigger()).toHaveFocus());
  });

  it("V9 [MSL-04] a non-empty search keeps Backspace as text", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        defaultValue={["upstreams:read"]}
        onValueChange={onValueChange}
      />,
    );
    await open(user);
    await user.type(search(), "ab{Backspace}");
    expect(search()).toHaveValue("a");
    expect(screen.getByRole("searchbox")).toBeInTheDocument();
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V9 [MSL-04] pressing a chip's remove control removes it", async () => {
    const { user } = renderWithProviders(
      <Scopes defaultValue={["upstreams:read", "upstreams:write"]} />,
    );
    await user.click(removeButton("upstreams:read"));
    expect(
      screen.queryByRole("button", { name: "Remove upstreams:read" }),
    ).toBeNull();
    expect(removeButton("upstreams:write")).toBeInTheDocument();
  });

  it("V9 [MSL-04] Tab order is the trigger then each chip remove button", async () => {
    const { user } = renderWithProviders(
      <Scopes defaultValue={["upstreams:read", "upstreams:write"]} />,
    );
    await user.tab();
    expect(trigger()).toHaveFocus();
    await user.tab();
    expect(removeButton("upstreams:read")).toHaveFocus();
    await user.tab();
    expect(removeButton("upstreams:write")).toHaveFocus();
  });

  it("V10 [MSL-07] emits catalog order; headers are not options; hidden inputs follow the catalog", async () => {
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <form aria-label="scopes form">
        <Scopes name="scopes" onValueChange={onValueChange} />
      </form>,
    );
    await open(user);
    await user.click(option("packages:read"));
    await user.click(option("governance:read"));
    expect(onValueChange).toHaveBeenLastCalledWith([
      "governance:read",
      "packages:read",
    ]);
    const headers = Array.from(
      document.querySelectorAll("[data-slot=multi-select-group-label]"),
    );
    expect(headers.map((h) => h.textContent)).toEqual([
      "Upstreams",
      "Governance",
      "Packages",
      "Tokens",
    ]);
    expect(headers.every((h) => h.getAttribute("aria-hidden") === "true")).toBe(
      true,
    );
    expect(optionEls()).toHaveLength(8);
    const form = container.querySelector("form")!;
    expect(new FormData(form).getAll("scopes")).toEqual([
      "governance:read",
      "packages:read",
    ]);
  });

  it("V10 [MSL-07] chips follow the catalog too", () => {
    renderWithProviders(
      <Scopes
        defaultValue={["tokens:read", "upstreams:read", "packages:read"]}
      />,
    );
    const chips = Array.from(
      document.querySelectorAll("[data-slot=multi-select-chip]"),
    ).map((c) => c.getAttribute("data-value"));
    expect(chips).toEqual(["upstreams:read", "packages:read", "tokens:read"]);
  });

  it("V11 [MSL-08] min and max report the limit after a change, not on mount", async () => {
    const onValidityChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        min={1}
        max={2}
        defaultValue={["upstreams:read"]}
        onValidityChange={onValidityChange}
      />,
    );
    expect(onValidityChange).not.toHaveBeenCalled();
    await open(user);
    await user.click(option("upstreams:read"));
    expect(onValidityChange).toHaveBeenLastCalledWith({
      valid: false,
      reason: "min",
      message: "Choose from 1 to 2 options.",
    });
    await user.click(option("upstreams:read"));
    expect(onValidityChange).toHaveBeenLastCalledWith({ valid: true });
    await user.click(option("upstreams:write"));
    expect(onValidityChange).toHaveBeenLastCalledWith({ valid: true });
    await user.click(option("tokens:read"));
    expect(onValidityChange).toHaveBeenLastCalledWith({
      valid: false,
      reason: "max",
      message: "Choose from 1 to 2 options.",
    });
  });

  it("V11 [MSL-08] limitMessage is overridable and phrases one-sided limits", async () => {
    const onValidityChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        min={1}
        defaultValue={["upstreams:read"]}
        onValidityChange={onValidityChange}
        messages={{
          limitMessage: (min, max) => `Choose ${min} to ${max} scopes`,
        }}
      />,
    );
    await open(user);
    await user.click(option("upstreams:read"));
    expect(onValidityChange).toHaveBeenLastCalledWith({
      valid: false,
      reason: "min",
      message: "Choose 1 to undefined scopes",
    });
    cleanup();
    const spy = vi.fn();
    const b = renderWithProviders(
      <Scopes
        max={1}
        defaultValue={["upstreams:read"]}
        onValidityChange={spy}
      />,
    );
    await open(b.user);
    await b.user.click(option("upstreams:write"));
    expect(spy).toHaveBeenLastCalledWith({
      valid: false,
      reason: "max",
      message: "Choose at most 1 option.",
    });
  });

  it("V12 [MSL-09] an unavailable option is focusable, aria-disabled, blocked, and explains itself", async () => {
    const onValueChange = vi.fn();
    const options = SCOPES.map((o) =>
      o.value === "tokens:write"
        ? { ...o, unavailable: { reason: "Needs the Admin role" } }
        : o,
    );
    const { user } = renderWithProviders(
      <Scopes options={options} onValueChange={onValueChange} />,
    );
    await open(user);
    const row = option("tokens:write");
    expect(row).toHaveAttribute("aria-disabled", "true");
    expect(row).toHaveAttribute("data-unavailable");
    await user.hover(row);
    expect(
      await screen.findByRole("tooltip", undefined, { timeout: 3000 }),
    ).toHaveTextContent("Needs the Admin role");
    await user.click(row);
    expect(onValueChange).not.toHaveBeenCalled();
    expect(row).toHaveAttribute("aria-selected", "false");
    // Reachable with the arrow keys, Enter does nothing.
    await user.keyboard("{ArrowDown}".repeat(7));
    expect(search()).toHaveAttribute("aria-activedescendant", row.id);
    await user.keyboard("{Enter}");
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V12 [CC-27] a whole-control unavailable stays focusable, never opens and keeps its chips", async () => {
    const { user, container } = renderWithProviders(
      <Scopes
        unavailable={{ reason: "Read-only Organization" }}
        defaultValue={["upstreams:read"]}
      />,
    );
    const root = container.querySelector<HTMLElement>(
      "[data-slot=multi-select]",
    )!;
    expect(root).toHaveAttribute("data-unavailable");
    expect(root).toHaveAttribute("data-disabled");
    expect(trigger()).toHaveAttribute("aria-disabled", "true");
    expect(trigger()).not.toBeDisabled();
    trigger().focus();
    expect(trigger()).toHaveFocus();
    await user.click(trigger());
    await user.keyboard("{ArrowDown}");
    expect(screen.queryByRole("searchbox")).toBeNull();
    expect(trigger()).toHaveAttribute("aria-expanded", "false");
    await user.click(removeButton("upstreams:read"));
    expect(removeButton("upstreams:read")).toBeInTheDocument();
  });

  it("V12 [CC-27] disabled is native and marks data-disabled only", async () => {
    const { user, container } = renderWithProviders(
      <Scopes disabled defaultValue={["upstreams:read"]} />,
    );
    const root = container.querySelector<HTMLElement>(
      "[data-slot=multi-select]",
    )!;
    expect(root).toHaveAttribute("data-disabled");
    expect(root).not.toHaveAttribute("data-unavailable");
    expect(trigger()).toBeDisabled();
    await user.click(removeButton("upstreams:read")).catch(() => {});
    expect(removeButton("upstreams:read")).toBeInTheDocument();
  });

  it("V13 [MSL-06] form fires per toggle", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes onValueChange={onValueChange} />,
    );
    await open(user);
    await user.click(option("upstreams:read"));
    await user.click(option("upstreams:write"));
    expect(onValueChange.mock.calls).toEqual([
      [["upstreams:read"]],
      [["upstreams:read", "upstreams:write"]],
    ]);
  });

  it.each([
    ["click outside", async (user: User) => user.click(document.body)],
    ["Escape", async (user: User) => user.keyboard("{Escape}")],
    ["Tab", async (user: User) => user.keyboard("{Tab}")],
  ])(
    "V13 [MSL-06] filter fires once on close with the final set (%s)",
    async (_, close) => {
      const onValueChange = vi.fn();
      const { user } = renderWithProviders(
        <Scopes variant="filter" onValueChange={onValueChange} />,
      );
      await open(user);
      await user.click(option("tokens:read"));
      await user.click(option("upstreams:read"));
      expect(onValueChange).not.toHaveBeenCalled();
      // The draft shows while open.
      expect(
        document.querySelectorAll("[data-slot=multi-select-chip]"),
      ).toHaveLength(2);
      await close(user);
      await waitFor(() => expect(screen.queryByRole("searchbox")).toBeNull());
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith([
        "upstreams:read",
        "tokens:read",
      ]);
    },
  );

  it("V13 [MSL-06] filter does not fire when the set is unchanged", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        variant="filter"
        defaultValue={["tokens:read"]}
        onValueChange={onValueChange}
      />,
    );
    await open(user);
    await user.click(option("upstreams:read"));
    await user.click(option("upstreams:read"));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("searchbox")).toBeNull());
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V13 [MSL-06] a controlled value change while open replaces the draft", async () => {
    function Host() {
      const [v, setV] = useState<readonly string[]>([]);
      return (
        <>
          <button type="button" onClick={() => setV(["tokens:write"])}>
            external
          </button>
          <Scopes variant="filter" value={v} onValueChange={setV} defaultOpen />
        </>
      );
    }
    const { user } = renderWithProviders(<Host />);
    await screen.findByRole("searchbox");
    await user.click(option("upstreams:read"));
    expect(option("upstreams:read")).toHaveAttribute("aria-selected", "true");
    act(() => screen.getByRole("button", { name: "external" }).click());
    await waitFor(() =>
      expect(option("tokens:write")).toHaveAttribute("aria-selected", "true"),
    );
    expect(option("upstreams:read")).toHaveAttribute("aria-selected", "false");
  });

  it("V13 [MSL-06] removing a chip while a filter is closed applies at once", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        variant="filter"
        defaultValue={["tokens:read"]}
        onValueChange={onValueChange}
      />,
    );
    await user.click(removeButton("tokens:read"));
    expect(onValueChange).toHaveBeenCalledWith([]);
  });

  it("V14 [MSL-10] selectAll warns with two groups or over 50 and hides the button", async () => {
    const { user } = renderWithProviders(<Scopes selectAll />);
    expect(warned("MSL-10")).toBe(true);
    await open(user);
    expect(screen.queryByRole("button", { name: "Select all" })).toBeNull();
    cleanup();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <Scopes
        selectAll
        options={Array.from({ length: 51 }, (_, i) => ({
          value: `o${i}`,
          label: `o${i}`,
        }))}
      />,
    );
    expect(warned("MSL-10")).toBe(true);
  });

  it("V14 [MSL-10] Select all fills one group and Clear all empties", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes options={FLAT} selectAll onValueChange={onValueChange} />,
    );
    expect(warned("MSL-10")).toBe(false);
    await open(user);
    await user.click(screen.getByRole("button", { name: "Select all" }));
    expect(onValueChange).toHaveBeenLastCalledWith(FLAT.map((o) => o.value));
    expect(screen.getByText("8 selected")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear all" }));
    expect(onValueChange).toHaveBeenLastCalledWith([]);
    expect(screen.getByText("0 selected")).toBeInTheDocument();
  });

  it("V14 [MSL-10] Select all skips options that are unavailable", async () => {
    const onValueChange = vi.fn();
    const options = FLAT.map((o, i) =>
      i === 0 ? { ...o, unavailable: { reason: "No" } } : o,
    );
    const { user } = renderWithProviders(
      <Scopes options={options} selectAll onValueChange={onValueChange} />,
    );
    await open(user);
    await user.click(screen.getByRole("button", { name: "Select all" }));
    expect(onValueChange.mock.lastCall?.[0]).toHaveLength(7);
  });

  it("V15 [MSL-03] renders chips 1 to 3 and two +N chips with N-3 and N-2", () => {
    renderWithProviders(
      <Scopes defaultValue={SCOPES.slice(0, 7).map((o) => o.value)} />,
    );
    expect(
      document.querySelectorAll("[data-slot=multi-select-chip]"),
    ).toHaveLength(3);
    const more = Array.from(
      document.querySelectorAll("[data-slot=multi-select-overflow]"),
    );
    expect(more.map((m) => m.textContent)).toEqual(["+4", "+5"]);
    expect(
      screen.getByRole("button", { name: "Show 4 more selected options" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Show 5 more selected options" }),
    ).toBeInTheDocument();
    // The narrow chip is hidden by the container query, the wide +N by the same query.
    const chips = document.querySelectorAll("[data-slot=multi-select-chip]");
    expect(chips[2]?.className).toContain("@max-cq-sm/x-multi-select:hidden");
    expect(more[0]?.className).toContain("@max-cq-sm/x-multi-select:hidden");
    expect(more[1]?.className).toContain(
      "@max-cq-sm/x-multi-select:inline-flex",
    );
  });

  it("V15 [MSL-03] three chips have no wide +N, only the narrow +1", () => {
    renderWithProviders(
      <Scopes defaultValue={SCOPES.slice(0, 3).map((o) => o.value)} />,
    );
    expect(
      Array.from(
        document.querySelectorAll("[data-slot=multi-select-overflow]"),
      ).map((m) => m.textContent),
    ).toEqual(["+1"]);
  });

  it("V15 [MSL-03] the +N chip reopens the popup", async () => {
    const { user } = renderWithProviders(
      <Scopes defaultValue={SCOPES.slice(0, 7).map((o) => o.value)} />,
    );
    await user.click(
      screen.getByRole("button", { name: "Show 4 more selected options" }),
    );
    await screen.findByRole("searchbox");
    expect(screen.getByText("7 selected")).toBeInTheDocument();
  });

  it("V16 [G-65] selectedCount is announced once per change, plural aware, after 300 ms", async () => {
    const spy = vi.fn();
    const { user } = renderWithProviders(
      withAnnounce(spy, <Scopes options={FLAT} />),
    );
    await open(user);
    await user.click(option("Value 0"));
    expect(spy).not.toHaveBeenCalled();
    await waitFor(() => expect(spy).toHaveBeenCalledTimes(1), { timeout: 900 });
    expect(spy).toHaveBeenCalledWith("1 selected", {
      politeness: "polite",
      key: "multi-select:count",
    });
    await user.click(option("Value 1"));
    await user.click(option("Value 2"));
    await waitFor(() => expect(spy).toHaveBeenCalledTimes(2), { timeout: 900 });
    expect(spy.mock.lastCall?.[0]).toBe("3 selected");
  });

  it("V17 [CC-25] one hidden input per selected value, none without a name", async () => {
    const { container, rerender } = renderWithProviders(
      <form>
        <Scopes
          name="scopes"
          form="f1"
          defaultValue={["tokens:read", "upstreams:read"]}
        />
      </form>,
    );
    const inputs = Array.from(
      container.querySelectorAll<HTMLInputElement>("input[type=hidden]"),
    );
    expect(
      inputs.map((i) => [i.name, i.value, i.getAttribute("form")]),
    ).toEqual([
      ["scopes", "upstreams:read", "f1"],
      ["scopes", "tokens:read", "f1"],
    ]);
    rerender(
      <form>
        <Scopes defaultValue={["tokens:read"]} />
      </form>,
    );
    expect(container.querySelectorAll("input[type=hidden]")).toHaveLength(0);
  });

  it("V17 [CC-36] messages override every string", async () => {
    const { user } = renderWithProviders(
      <Scopes
        defaultValue={SCOPES.slice(0, 5).map((o) => o.value)}
        status="ready"
        messages={{
          selectedCount: (n) => `${n} gewählt`,
          clearAll: "Leeren",
          selectAll: "Alle",
          removeLabel: (l) => `Entfernen ${l}`,
          overflowLabel: (n) => `${n} weitere`,
          overflowText: (n) => `plus ${n}`,
          searchLabel: "Suchen",
          noResults: (q) => `Nichts für ${q}`,
        }}
      />,
    );
    expect(
      screen.getByRole("button", { name: "Entfernen upstreams:read" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "2 weitere" })).toHaveTextContent(
      "plus 2",
    );
    await user.click(trigger());
    expect(
      await screen.findByRole("searchbox", { name: "Suchen" }),
    ).toBeInTheDocument();
    expect(screen.getByText("5 gewählt")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Leeren" })).toBeInTheDocument();
    await user.type(screen.getByRole("searchbox"), "zzz");
    expect(screen.getByText("Nichts für zzz")).toBeInTheDocument();
  });

  it("V18 [CC-36] the list, its buttons and the chips come from the catalog", async () => {
    const { user } = renderWithProviders(
      <Scopes
        defaultValue={SCOPES.slice(0, 5).map((o) => o.value)}
        selectAll
        options={g("Upstreams", "upstreams:read", "upstreams:write")}
      />,
      { locale: "en-XA" },
    );
    await user.click(await screen.findByRole("combobox"));
    await screen.findByRole("searchbox");
    await user.type(screen.getByRole("searchbox"), "zzz");
    expect(
      untranslatedText(document.body, {
        allow: ["Scopes", "Select scopes", "Upstreams"],
      }),
    ).toEqual([]);
  });

  it("V18 [CC-45] axe: closed, open, chips, invalid, unavailable, loading, error", async () => {
    const cases: [string, ReactElement][] = [
      ["closed", <Scopes key="a" />],
      [
        "chips",
        <Scopes
          key="b"
          defaultValue={SCOPES.slice(0, 5).map((o) => o.value)}
        />,
      ],
      ["invalid", <Scopes key="c" invalid />],
      ["unavailable", <Scopes key="d" unavailable={{ reason: "Read-only" }} />],
      ["disabled", <Scopes key="e" disabled />],
      ["open", <Scopes key="f" defaultOpen defaultValue={["tokens:read"]} />],
      ["loading", <Scopes key="g" status="loading" defaultOpen />],
      [
        "error",
        <Scopes
          key="h"
          status="error"
          error={{ message: "Could not load", onRetry: () => {} }}
          defaultOpen
        />,
      ],
    ];
    for (const [name, ui] of cases) {
      const { baseElement, unmount } = renderWithProviders(ui);
      if (name === "open" || name === "loading" || name === "error") {
        await screen.findByRole("searchbox");
      }
      // The loading delay can fire while axe runs: keep its update inside act.
      let results: Awaited<ReturnType<typeof axe>> | undefined;
      await act(async () => {
        results = await axe(baseElement);
      });
      expect(results, name).toHaveNoViolations();
      unmount();
    }
  });

  it("R-39 invalid marks the trigger and the box, without changing any label", () => {
    const { container } = renderWithProviders(<Scopes invalid />);
    expect(trigger()).toHaveAttribute("aria-invalid", "true");
    expect(container.querySelector("[data-slot=multi-select]")).toHaveAttribute(
      "data-invalid",
    );
    expect(
      container.querySelector("[data-slot=multi-select-inner]"),
    ).toHaveAttribute("data-invalid");
  });

  it("empty search shows the no results row and the list is emptied", async () => {
    const { user } = renderWithProviders(<Scopes />);
    await open(user);
    await user.type(search(), "zzz");
    expect(optionEls()).toHaveLength(0);
    expect(screen.getByText("No results for “zzz”")).toBeInTheDocument();
    await user.clear(search());
    expect(optionEls()).toHaveLength(8);
  });

  it("search filters by label and highlights the first match", async () => {
    const { user } = renderWithProviders(<Scopes />);
    await open(user);
    await user.type(search(), "GOVERN");
    expect(optionNames()).toEqual(["governance:read", "governance:write"]);
    expect(search()).toHaveAttribute(
      "aria-activedescendant",
      optionEls()[0]!.id,
    );
  });

  it("error status shows the message and Retry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <Scopes
        status="error"
        error={{ message: "Could not load scopes", onRetry }}
        defaultOpen
      />,
    );
    await screen.findByRole("searchbox");
    expect(screen.getByText("Could not load scopes")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("renderOption replaces the row content and receives the state", async () => {
    const { user } = renderWithProviders(
      <Scopes
        defaultValue={["tokens:read"]}
        renderOption={(o, s) => (
          <span>
            {o.label}
            {s.selected ? " (on)" : ""}
          </span>
        )}
      />,
    );
    await open(user);
    expect(option("tokens:read (on)")).toBeInTheDocument();
  });

  it("field wires the label, description and error to the trigger", async () => {
    const { user } = renderWithProviders(
      <Field error="Choose at least 1 scope.">
        <FieldLabel>Scopes</FieldLabel>
        <MultiSelect options={SCOPES} placeholder="Select scopes" />
      </Field>,
    );
    const box = screen.getByRole("combobox", { name: "Scopes" });
    await user.tab();
    expect(box).toHaveFocus();
    await user.tab();
    await waitFor(() => expect(box).toHaveAttribute("aria-invalid", "true"));
    expect(box).toHaveAccessibleDescription("Choose at least 1 scope.");
  });

  it("the trigger shows the placeholder only while empty", () => {
    const { rerender } = renderWithProviders(<Scopes />);
    expect(trigger()).toHaveTextContent("Select scopes");
    rerender(<Scopes value={["tokens:read"]} />);
    expect(trigger()).toHaveTextContent("");
  });

  it("closing clears an uncontrolled search", async () => {
    const { user } = renderWithProviders(<Scopes />);
    await open(user);
    await user.type(search(), "tok");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("searchbox")).toBeNull());
    await open(user);
    expect(search()).toHaveValue("");
  });

  it("R-01 [spec 11] a coarse pointer opens a named sheet with the same search, list and footer", async () => {
    media = mockMatchMedia({ "(pointer: coarse)": true });
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes onValueChange={onValueChange} />,
    );
    await user.click(trigger());
    const dialog = await screen.findByRole("dialog", { name: "Scopes" });
    expect(within(dialog).getByRole("searchbox")).toHaveFocus();
    expect(within(dialog).getByRole("listbox")).toHaveAttribute(
      "aria-multiselectable",
      "true",
    );
    await user.click(
      within(dialog).getByRole("option", { name: "tokens:read" }),
    );
    expect(onValueChange).toHaveBeenCalledWith(["tokens:read"]);
    expect(within(dialog).getByText("1 selected")).toBeInTheDocument();
    expect(
      within(dialog).getByRole("button", { name: "Clear all" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("R-01 [MSL-06] a filter sheet applies the draft when it closes", async () => {
    media = mockMatchMedia({ "(pointer: coarse)": true });
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Scopes variant="filter" onValueChange={onValueChange} />,
    );
    await user.click(trigger());
    const dialog = await screen.findByRole("dialog");
    await user.click(
      within(dialog).getByRole("option", { name: "tokens:read" }),
    );
    expect(onValueChange).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(onValueChange).toHaveBeenCalledWith(["tokens:read"]),
    );
  });

  it("the sheet labels itself from aria-labelledby", async () => {
    media = mockMatchMedia({ "(pointer: coarse)": true });
    const { user } = renderWithProviders(
      <>
        <span id="lbl">Verdict filter</span>
        <MultiSelect options={FLAT} aria-labelledby="lbl" />
      </>,
    );
    await user.click(screen.getByRole("combobox", { name: "Verdict filter" }));
    expect(
      await screen.findByRole("dialog", { name: "Verdict filter" }),
    ).toBeInTheDocument();
  });

  it("fireEvent on the trigger works as a plain button press", () => {
    renderWithProviders(<Scopes />);
    fireEvent.click(trigger());
    expect(trigger()).toHaveAttribute("aria-expanded", "true");
  });
});
