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

import {
  AnchoredOverlay,
  AnchoredOverlayContent,
} from "@/components/anchored-overlay";
import { Field, FieldLabel } from "@/components/field";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "@/components/overlay-stack";
import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Combobox,
  ComboboxContent,
  ComboboxError,
  ComboboxField,
  ComboboxGroup,
  ComboboxInput,
  ComboboxItem,
  comboboxVariants,
  type ComboboxProps,
} from "./index";
import { MAX_ITEMS } from "./combobox";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let media: ReturnType<typeof mockMatchMedia> | undefined;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(async () => {
  vi.useRealTimers();
  cleanup();
  await new Promise((resolve) => setTimeout(resolve, 5));
  media?.restore();
  media = undefined;
  // V19 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const ECOSYSTEMS = [
  "npm",
  "PyPI",
  "Maven",
  "Go",
  "Cargo",
  "NuGet",
  "OCI (Docker)",
  "Helm",
  "Terraform",
  "apt",
  "Composer",
  "RPM",
  "Alpine (apk)",
  "RubyGems",
];

type Extra = Partial<ComboboxProps> & { input?: object; content?: ReactNode };

function Ecosystems({ input, content, ...root }: Extra) {
  return (
    <Combobox fieldName="Ecosystem" {...(root as object)}>
      <ComboboxField>
        <ComboboxInput
          aria-label="Ecosystem"
          placeholder="Search ecosystems"
          {...input}
        />
      </ComboboxField>
      <ComboboxContent>
        {content ??
          ECOSYSTEMS.map((name) => (
            <ComboboxItem key={name} value={name.toLowerCase()} label={name} />
          ))}
      </ComboboxContent>
    </Combobox>
  );
}

const input = () => screen.getByRole("combobox", { name: "Ecosystem" });
const options = () =>
  Array.from(document.querySelectorAll<HTMLElement>('[role="option"]'));
const optionNames = () => options().map((o) => o.textContent);
const listbox = () => document.querySelector<HTMLElement>('[role="listbox"]');

type User = ReturnType<typeof renderWithProviders>["user"];
async function openWithArrow(user: User) {
  await user.click(input());
  await user.keyboard("{ArrowDown}");
}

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

describe("Combobox", () => {
  it("V1 [CC-12] ref reaches the input", () => {
    const ref = createRef<HTMLInputElement>();
    renderWithProviders(<Ecosystems ref={ref} />);
    expect(ref.current).toBeInstanceOf(HTMLInputElement);
    expect(ref.current).toBe(input());
  });

  it("V2 [CC-13, CC-14, R-09] className and style on the field box, inputClassName on the input, ref on the input", () => {
    const ref = createRef<HTMLInputElement>();
    const { container } = renderWithProviders(
      <Ecosystems
        ref={ref}
        className="max-w-xs"
        style={{ marginTop: 3 }}
        inputClassName="text-mono"
      />,
    );
    const box = container.querySelector<HTMLElement>(
      '[data-slot="combobox-field"]',
    )!;
    expect(box.className.split(" ").at(-1)).toBe("max-w-xs");
    expect(box.className).not.toContain("max-w-[320px]");
    expect(box.style.marginTop).toBe("3px");
    expect(input().className).toContain("text-mono");
    expect(input().className.split(" ")).toContain("text-mono");
    expect(box.contains(ref.current)).toBe(true);
    expect(ref.current).toBe(input());
    expect(input().style.marginTop).toBe("");
  });

  it("V3 [CC-20] mirrors variant on the field and state on the input and the list", async () => {
    const { container, user } = renderWithProviders(<Ecosystems />);
    const box = container.querySelector('[data-slot="combobox-field"]');
    expect(box).toHaveAttribute("data-variant", "static");
    expect(input()).toHaveAttribute("data-state", "closed");
    await openWithArrow(user);
    expect(input()).toHaveAttribute("data-state", "open");
    expect(input()).toHaveAttribute("aria-expanded", "true");
    expect(
      document.querySelector('[data-slot="combobox-content"]'),
    ).toHaveAttribute("data-state", "open");
    expect(comboboxVariants({ variant: "remote" })).toBe("");
  });

  it("V4 [CC-22] controlled and uncontrolled parity for value, query and open", async () => {
    const un = {
      value: vi.fn(),
      query: vi.fn(),
      open: vi.fn(),
    };
    const first = renderWithProviders(
      <Ecosystems
        onValueChange={un.value}
        onQueryChange={un.query}
        onOpenChange={un.open}
      />,
    );
    await first.user.click(input());
    await first.user.keyboard("he");
    await first.user.keyboard("{Enter}");
    first.unmount();
    expect(input).toThrow();

    const co = { value: vi.fn(), query: vi.fn(), open: vi.fn() };
    function Controlled() {
      const [value, setValue] = useState<string | null>(null);
      const [query, setQuery] = useState("");
      const [open, setOpen] = useState(false);
      return (
        <Ecosystems
          value={value}
          onValueChange={(v: string | null) => {
            co.value(v);
            setValue(v);
          }}
          query={query}
          onQueryChange={(q: string) => {
            co.query(q);
            setQuery(q);
          }}
          open={open}
          onOpenChange={(o: boolean) => {
            co.open(o);
            setOpen(o);
          }}
        />
      );
    }
    const second = renderWithProviders(<Controlled />);
    await second.user.click(input());
    await second.user.keyboard("he");
    await second.user.keyboard("{Enter}");
    expect(co.value.mock.calls).toEqual(un.value.mock.calls);
    expect(co.query.mock.calls).toEqual(un.query.mock.calls);
    expect(co.open.mock.calls).toEqual(un.open.mock.calls);
    expect(un.value).toHaveBeenCalledWith("helm");
    expect(input()).toHaveValue("Helm");
  });

  it("V5 [CMB-02] combobox, listbox, options and the clear button expose the roles of section 9.1", async () => {
    const { user, container } = renderWithProviders(
      <Ecosystems defaultValue="cargo" />,
    );
    expect(input()).toHaveValue("Cargo");
    expect(input()).toHaveAttribute("aria-autocomplete", "list");
    expect(input()).toHaveAttribute("aria-expanded", "false");
    expect(input()).toHaveAttribute("aria-controls");
    expect(
      screen.getByRole("button", { name: "Clear Ecosystem" }),
    ).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
    await user.click(input());
    await waitFor(() => expect(listbox()).toBeInTheDocument());
    expect(input()).toHaveAttribute("aria-expanded", "true");
    expect(input().getAttribute("aria-controls")).toBe(listbox()!.id);
    expect(input().getAttribute("aria-activedescendant")).toBe(
      options().find((o) => o.getAttribute("aria-selected") === "true")!.id,
    );
    expect(options()).toHaveLength(14);
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V5 [CMB-02] the clear button clears the value, empties the field and returns focus to the input", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Ecosystems defaultValue="cargo" onValueChange={onValueChange} />,
    );
    await user.click(screen.getByRole("button", { name: "Clear Ecosystem" }));
    expect(onValueChange).toHaveBeenCalledWith(null);
    expect(input()).toHaveValue("");
    expect(input()).toHaveFocus();
    expect(
      screen.queryByRole("button", { name: "Clear Ecosystem" }),
    ).toBeNull();
  });

  it("V5 [CMB-02] the clear button leaves the tab order while the input is empty", () => {
    renderWithProviders(<Ecosystems defaultValue="cargo" query="" />);
    expect(
      screen.getByRole("button", { name: "Clear Ecosystem" }),
    ).toHaveAttribute("tabindex", "-1");
  });

  it("V5 [CMB-02] the clear button tooltip names it", async () => {
    const { user } = renderWithProviders(<Ecosystems defaultValue="cargo" />);
    await user.hover(screen.getByRole("button", { name: "Clear Ecosystem" }));
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Clear Ecosystem",
    );
  });

  it("V6 [CMB-04] loading shows nothing at 299 ms, the spinner row at 300 ms and stays until 500 ms after, prior options kept", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const ui = (status: "loading" | "ready") => (
      <Ecosystems
        variant="remote"
        onSearch={() => { }}
        resultsFor=""
        status={status}
        open
      />
    );
    const { rerender, container } = renderWithProviders(ui("loading"));
    const field = container.querySelector('[data-slot="combobox-field"]')!;
    act(() => vi.advanceTimersByTime(299));
    expect(screen.queryByText("Loading results")).toBeNull();
    expect(field).not.toHaveAttribute("data-loading");
    expect(optionNames()).toContain("npm");
    act(() => vi.advanceTimersByTime(1));
    expect(screen.getByText("Loading results")).toBeInTheDocument();
    expect(field).toHaveAttribute("data-loading");
    expect(listbox()).toHaveAttribute("aria-busy", "true");
    expect(optionNames()).toContain("npm");
    // Ready again after 100 ms: the indicator holds until 500 ms after it appeared.
    act(() => vi.advanceTimersByTime(100));
    rerender(ui("ready"));
    act(() => vi.advanceTimersByTime(399));
    expect(screen.getByText("Loading results")).toBeInTheDocument();
    expect(optionNames()).toContain("npm");
    act(() => vi.advanceTimersByTime(1));
    expect(screen.queryByText("Loading results")).toBeNull();
    expect(field).not.toHaveAttribute("data-loading");
  });

  it("V6 [CMB-04] a search that ends before 300 ms never shows the indicator", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const ui = (status: "loading" | "ready") => (
      <Ecosystems
        variant="remote"
        onSearch={() => { }}
        resultsFor=""
        status={status}
        open
      />
    );
    const { rerender } = renderWithProviders(ui("loading"));
    act(() => vi.advanceTimersByTime(200));
    rerender(ui("ready"));
    act(() => vi.advanceTimersByTime(1000));
    expect(screen.queryByText("Loading results")).toBeNull();
  });

  it("V6 [CMB-04] an initial remote load shows skeleton rows after 300 ms", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const { container } = renderWithProviders(
      <Ecosystems
        variant="remote"
        onSearch={() => { }}
        resultsFor=""
        status="loading"
        open
        content={[]}
      />,
    );
    act(() => vi.advanceTimersByTime(299));
    expect(document.querySelector('[data-slot="combobox-content"]')).toBeNull();
    act(() => vi.advanceTimersByTime(1));
    expect(
      document.querySelector('[data-slot="skeleton-list-rows"]'),
    ).toBeInTheDocument();
    expect(screen.getByText("Loading results")).toBeInTheDocument();
    expect(container).toBeInTheDocument();
  });

  it("V7 [CMB-03] remote: no search for 1 character, one call 200 ms after the last of several keystrokes", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const onSearch = vi.fn();
    renderWithProviders(
      <Ecosystems variant="remote" onSearch={onSearch} resultsFor="" />,
    );
    fireEvent.change(input(), { target: { value: "p" } });
    act(() => vi.advanceTimersByTime(1000));
    expect(onSearch).not.toHaveBeenCalled();
    fireEvent.change(input(), { target: { value: "py" } });
    act(() => vi.advanceTimersByTime(150));
    fireEvent.change(input(), { target: { value: "pyp" } });
    act(() => vi.advanceTimersByTime(150));
    fireEvent.change(input(), { target: { value: "pypi" } });
    act(() => vi.advanceTimersByTime(199));
    expect(onSearch).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    expect(onSearch).toHaveBeenCalledTimes(1);
    expect(onSearch).toHaveBeenCalledWith("pypi");
  });

  it("V7 [CMB-03] a response for an old query is not rendered and the previous results stay", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const item = (name: string) => (
      <ComboboxItem key={name} value={name} label={name} />
    );
    const ui = (resultsFor: string, names: string[]) => (
      <Ecosystems
        variant="remote"
        onSearch={() => { }}
        resultsFor={resultsFor}
        content={names.map(item)}
      />
    );
    const { rerender } = renderWithProviders(ui("", ["alpha", "beta"]));
    fireEvent.change(input(), { target: { value: "ac" } });
    act(() => vi.advanceTimersByTime(200));
    expect(optionNames()).toEqual(["alpha", "beta"]);
    // A slow response to an older query ("a") arrives late.
    rerender(ui("a", ["stale"]));
    expect(optionNames()).toEqual(["alpha", "beta"]);
    rerender(ui("ac", ["acme"]));
    expect(optionNames()).toEqual(["acme"]);
  });

  it("V8 [CMB-09] the list is portaled into the overlay root at the menu layer and holds no popover", async () => {
    const { user } = renderWithProviders(<Ecosystems />);
    await openWithArrow(user);
    const content = document.querySelector<HTMLElement>(
      '[data-slot="combobox-content"]',
    )!;
    expect(content.closest("[data-overlay-root]")).toBeTruthy();
    expect(content).toHaveAttribute("role", "presentation");
    expect(content).toHaveAttribute("data-layer", "menu");
    expect(content.querySelector('[data-overlay-kind="popover"]')).toBeNull();
  });

  it("V8 [CMB-09] inside a dialog the list takes the dialog-menu layer", async () => {
    const { user } = renderWithProviders(
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent>
          <ModalLayerTitle>Add upstream</ModalLayerTitle>
          <Ecosystems />
        </ModalLayerContent>
      </ModalLayer>,
    );
    await openWithArrow(user);
    expect(
      document.querySelector('[data-slot="combobox-content"]'),
    ).toHaveAttribute("data-layer", "dialog-menu");
  });

  it("V8 [CMB-09, G-75] a combobox inside a popover is refused", async () => {
    const { user } = renderWithProviders(
      <AnchoredOverlay owner="popover" defaultOpen>
        <AnchoredOverlayContent role="dialog" aria-label="Filters">
          <Ecosystems />
        </AnchoredOverlayContent>
      </AnchoredOverlay>,
    );
    errors.mockClear();
    await expect(openWithArrow(user)).rejects.toBeTruthy();
    errors.mockClear();
  });

  it("V9 [CMB-06] an empty result renders the explicit empty row with the query", async () => {
    const { user } = renderWithProviders(<Ecosystems />);
    await user.click(input());
    await user.keyboard("zzz");
    expect(await screen.findByText("No results for “zzz”")).toBeInTheDocument();
    expect(options()).toHaveLength(0);
  });

  it("V9 [CC-36] the clear button and the empty row come from the catalog", async () => {
    const { user } = renderWithProviders(<Ecosystems />, { locale: "en-XA" });
    await user.click(await screen.findByRole("combobox"));
    await user.keyboard("zzz");
    await waitFor(() =>
      expect(document.querySelector('[data-slot="combobox-empty"]')).not.toBe(
        null,
      ),
    );
    expect(
      untranslatedText(document.body, {
        allow: ["Ecosystem", "Search ecosystems"],
      }),
    ).toEqual([]);
  });

  it("V9 [CMB-06] a ready remote list with no items still renders the empty row", async () => {
    const { user } = renderWithProviders(
      <Ecosystems
        variant="remote"
        onSearch={() => { }}
        resultsFor=""
        content={[]}
      />,
    );
    await openWithArrow(user);
    expect(await screen.findByText("No results")).toBeInTheDocument();
  });

  it("V9 [CMB-06] the error row shows the message and Retry calls onRetry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <Ecosystems
        status="error"
        error={{ message: "Could not load tenants.", onRetry }}
        open
      />,
    );
    expect(screen.getByText("Could not load tenants.")).toBeInTheDocument();
    expect(options()).toHaveLength(0);
    await user.click(await screen.findByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(
      document.querySelector('[data-slot="combobox-error"] svg'),
    ).toBeInTheDocument();
  });

  it("V9 [CMB-06] a ComboboxError child overrides the copy of the derived row", () => {
    renderWithProviders(
      <Ecosystems
        status="error"
        error={{ message: "x" }}
        open
        content={<ComboboxError>Tenants are unreachable</ComboboxError>}
      />,
    );
    expect(screen.getByText("Tenants are unreachable")).toBeInTheDocument();
    expect(screen.queryByText("x")).toBeNull();
  });

  it("V10 [CMB-08] ArrowDown opens, moves the highlight and Enter selects", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Ecosystems onValueChange={onValueChange} />,
    );
    input().focus();
    expect(listbox()).toBeNull();
    await user.keyboard("{ArrowDown}");
    await waitFor(() => expect(listbox()).toBeInTheDocument());
    expect(input()).toHaveFocus();
    expect(options()[0]).toHaveAttribute("data-highlighted");
    await user.keyboard("{ArrowDown}");
    expect(options()[1]).toHaveAttribute("data-highlighted");
    expect(input().getAttribute("aria-activedescendant")).toBe(
      options()[1]!.id,
    );
    await user.keyboard("{ArrowUp}");
    expect(options()[0]).toHaveAttribute("data-highlighted");
    await user.keyboard("{ArrowDown}{Enter}");
    expect(onValueChange).toHaveBeenCalledWith("pypi");
    expect(input()).toHaveValue("PyPI");
    expect(listbox()).toBeNull();
    expect(input()).toHaveFocus();
  });

  it("V10 [CMB-08] Escape closes and a second Escape restores the committed text", async () => {
    const { user } = renderWithProviders(<Ecosystems defaultValue="cargo" />);
    await user.click(input());
    await user.keyboard("zz");
    expect(input()).toHaveValue("Cargozz");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(listbox()).toBeNull());
    expect(input()).toHaveValue("Cargozz");
    await user.keyboard("{Escape}");
    expect(input()).toHaveValue("Cargo");
    expect(listbox()).toBeNull();
    expect(input()).toHaveFocus();
  });

  it("V10 [CMB-08] Tab commits nothing, closes the list and moves on", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <>
        <Ecosystems onValueChange={onValueChange} />
        <button type="button">After</button>
      </>,
    );
    await user.click(input());
    await user.keyboard("he");
    await user.tab();
    expect(onValueChange).not.toHaveBeenCalled();
    await waitFor(() => expect(listbox()).toBeNull());
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
  });

  it("V10 [CMB-08] Home and End move the caret in the input, not the highlight", async () => {
    const { user } = renderWithProviders(<Ecosystems />);
    await user.click(input());
    await user.keyboard("he");
    await user.keyboard("{ArrowDown}");
    const before = input().getAttribute("aria-activedescendant");
    await user.keyboard("{Home}");
    expect(input().getAttribute("aria-activedescendant")).toBe(before);
    expect((input() as HTMLInputElement).selectionStart).toBe(0);
    await user.keyboard("{End}");
    expect((input() as HTMLInputElement).selectionStart).toBe(2);
    expect(input().getAttribute("aria-activedescendant")).toBe(before);
  });

  it("V10 [CMB-08] Enter with the list closed is left to the form", async () => {
    const onSubmit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <form onSubmit={onSubmit}>
        <Ecosystems />
        <button type="submit">Save</button>
      </form>,
    );
    input().focus();
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("V11 [CMB-07] blur with unmatched text reverts to the committed value and calls onRevert", async () => {
    const onRevert = vi.fn();
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <>
        <Ecosystems
          defaultValue="cargo"
          onRevert={onRevert}
          onValueChange={onValueChange}
        />
        <button type="button">After</button>
      </>,
    );
    await user.click(input());
    await user.clear(input());
    await user.keyboard("nonsense");
    await user.click(screen.getByRole("button", { name: "After" }));
    expect(input()).toHaveValue("Cargo");
    expect(onRevert).toHaveBeenCalledWith("nonsense");
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V11 [CMB-07] clearing the text and leaving restores the label without calling onRevert", async () => {
    const onRevert = vi.fn();
    const { user } = renderWithProviders(
      <>
        <Ecosystems defaultValue="cargo" onRevert={onRevert} />
        <button type="button">After</button>
      </>,
    );
    await user.click(input());
    await user.clear(input());
    await user.click(screen.getByRole("button", { name: "After" }));
    expect(input()).toHaveValue("Cargo");
    expect(onRevert).not.toHaveBeenCalled();
  });

  it("V11 [CMB-07] creatable: Enter on unmatched text calls onCommit and leaves the value alone", async () => {
    const onCommit = vi.fn();
    const onValueChange = vi.fn();
    const onRevert = vi.fn();
    const { user } = renderWithProviders(
      <>
        <Ecosystems
          creatable
          onCommit={onCommit}
          onValueChange={onValueChange}
          onRevert={onRevert}
        />
        <button type="button">After</button>
      </>,
    );
    await user.click(input());
    await user.keyboard("zebra{Enter}");
    expect(onCommit).toHaveBeenCalledWith("zebra");
    expect(onValueChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "After" }));
    expect(input()).toHaveValue("zebra");
    expect(onRevert).not.toHaveBeenCalled();
  });

  it("V11 [CMB-07] creatable: Enter on a highlighted match still selects the option", async () => {
    const onCommit = vi.fn();
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <Ecosystems
        creatable
        onCommit={onCommit}
        onValueChange={onValueChange}
      />,
    );
    await user.click(input());
    await user.keyboard("helm{Enter}");
    expect(onValueChange).toHaveBeenCalledWith("helm");
    expect(onCommit).not.toHaveBeenCalled();
  });

  it("V12 [CC-27] unavailable: focusable, aria-disabled, never opens, tooltip gives the reason", async () => {
    const { user } = renderWithProviders(
      <Ecosystems unavailable={{ reason: "Requires upstreams:read" }} />,
    );
    await user.tab();
    expect(input()).toHaveFocus();
    expect(input()).toHaveAttribute("aria-disabled", "true");
    expect(input()).toHaveAttribute("readonly");
    expect(
      await screen.findByRole("tooltip", undefined, { timeout: 3000 }),
    ).toHaveTextContent("Requires upstreams:read");
    expect(input()).toHaveAccessibleDescription("Requires upstreams:read");
    await user.keyboard("{ArrowDown}zz");
    expect(listbox()).toBeNull();
    expect(input()).toHaveValue("");
  });

  it("V12 [CMB-01] a static combobox with 12 or fewer options warns to use Select", () => {
    renderWithProviders(
      <Ecosystems
        content={ECOSYSTEMS.slice(0, 5).map((n) => (
          <ComboboxItem key={n} value={n} label={n} />
        ))}
      />,
    );
    expect(warned("use Select for 12 or fewer")).toBe(true);
  });

  it("V12 [CMB-01] 13 options do not warn", () => {
    renderWithProviders(<Ecosystems />);
    expect(warned("use Select")).toBe(false);
  });

  it("V12 [CC-27] disabled blocks the input and the list", async () => {
    const { user } = renderWithProviders(<Ecosystems disabled />);
    expect(input()).toBeDisabled();
    await user.click(input());
    expect(listbox()).toBeNull();
  });

  it("V13 [CMB-11] the match is a mark with weight, not colour alone", async () => {
    const { user } = renderWithProviders(<Ecosystems />);
    await user.click(input());
    await user.keyboard("com");
    const mark = await screen.findByText("Com", { selector: "mark" });
    expect(mark.className).toContain("font-semibold");
    expect(mark.className).toContain("bg-match-bg");
    expect(optionNames()).toEqual(
      ["Cornpm".replace("npm", "") + "mposer"].map(() => "Composer"),
    );
  });

  it("V13 [CMB-11] a mono item uses the mono family", async () => {
    const { user } = renderWithProviders(
      <Ecosystems
        content={ECOSYSTEMS.map((n) => (
          <ComboboxItem key={n} value={n} label={n} mono />
        ))}
      />,
    );
    await openWithArrow(user);
    expect(within(options()[0]!).getByText("npm").className).toContain(
      "font-mono",
    );
  });

  it("V13 [CMB-11] the filter is a case-insensitive substring over label and keywords", async () => {
    const { user } = renderWithProviders(
      <Ecosystems
        content={[
          ...ECOSYSTEMS.map((n) => (
            <ComboboxItem key={n} value={n} label={n} />
          )),
          <ComboboxItem
            key="k"
            value="k"
            label="Kubernetes"
            keywords={["helm charts"]}
          />,
        ]}
      />,
    );
    await user.click(input());
    await user.keyboard("HARTS");
    expect(optionNames()).toEqual(["Kubernetes"]);
    expect(document.querySelector("mark")).toBeNull();
  });

  it("V14 [CMB-05] at most 50 options render and the footer states the exact count", async () => {
    warns.mockClear();
    const many = Array.from({ length: 60 }, (_, i) => (
      <ComboboxItem key={i} value={`p${i}`} label={`pkg-${i}`} />
    ));
    const { user } = renderWithProviders(
      <Ecosystems
        variant="remote"
        onSearch={() => { }}
        resultsFor=""
        total={1240}
        content={many}
      />,
    );
    await openWithArrow(user);
    expect(options()).toHaveLength(MAX_ITEMS);
    expect(
      screen.getByText(
        "Showing 50 of 1,240. Keep typing to narrow the results.",
      ),
    ).toBeInTheDocument();
    expect(warned("at most 50 options")).toBe(true);
  });

  it("V14 [CMB-05] no footer when everything is shown", async () => {
    const { user } = renderWithProviders(<Ecosystems />);
    await openWithArrow(user);
    expect(screen.queryByText(/Showing/)).toBeNull();
  });

  it("V14 [CMB-05] the list is capped at 8 visible rows by max height", async () => {
    const { user } = renderWithProviders(<Ecosystems />);
    await openWithArrow(user);
    expect(screen.getByRole("listbox").className).toContain(
      "max-h-[calc(var(--control-h)*8)]",
    );
    expect(screen.getByRole("listbox").className).toContain(
      "pointer-coarse:max-h-[calc(var(--control-h)*6)]",
    );
  });

  it("V15 [CMB-10] a tenant option shows the Organization as secondary text", async () => {
    const { user } = renderWithProviders(
      <Ecosystems
        content={[
          ...ECOSYSTEMS.map((n) => (
            <ComboboxItem key={n} value={n} label={n} />
          )),
          <ComboboxItem
            key="t"
            value="t"
            label="platform-team"
            mono
            secondary="acme-corp"
          />,
        ]}
      />,
    );
    await user.click(input());
    await user.keyboard("platform");
    const row = screen.getByRole("option");
    expect(within(row).getByText("acme-corp")).toBeInTheDocument();
  });

  it("V16 [G-65] results, no results, selection and revert are announced politely", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const spy = vi.fn();
    const onRevert = vi.fn();
    renderWithProviders(
      withAnnounce(
        spy,
        <>
          <Ecosystems onRevert={onRevert} />
          <button type="button">After</button>
        </>,
      ),
    );
    fireEvent.change(input(), { target: { value: "p" } });
    act(() => vi.advanceTimersByTime(199));
    expect(spy).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    const withP = ECOSYSTEMS.filter((n) =>
      n.toLowerCase().includes("p"),
    ).length;
    expect(spy).toHaveBeenLastCalledWith(`${withP} results`, {
      politeness: "polite",
      key: "combobox:results",
    });
    fireEvent.change(input(), { target: { value: "zzz" } });
    act(() => vi.advanceTimersByTime(200));
    expect(spy).toHaveBeenLastCalledWith("No results", {
      politeness: "polite",
      key: "combobox:results",
    });
    fireEvent.change(input(), { target: { value: "helm" } });
    act(() => vi.advanceTimersByTime(200));
    expect(spy).toHaveBeenLastCalledWith("1 result", expect.anything());
    fireEvent.keyDown(input(), { key: "Enter" });
    expect(spy).toHaveBeenLastCalledWith("Helm selected", {
      politeness: "polite",
      key: "combobox:selected",
    });
    fireEvent.change(input(), { target: { value: "nonsense" } });
    act(() => input().focus());
    act(() => screen.getByRole("button", { name: "After" }).focus());
    expect(spy).toHaveBeenLastCalledWith(
      "That text doesn't match an option. Choose a value from the list.",
      {
        politeness: "polite",
        key: "combobox:revert",
      },
    );
    expect(onRevert).toHaveBeenCalledWith("nonsense");
  });

  it("V17 [CC-25] the hidden input carries the committed value and is empty when null", async () => {
    const { user, container } = renderWithProviders(
      <form>
        <Ecosystems name="ecosystem" />
      </form>,
    );
    const form = container.querySelector("form")!;
    expect(new FormData(form).get("ecosystem")).toBe("");
    await user.click(input());
    await user.keyboard("helm{Enter}");
    expect(new FormData(form).get("ecosystem")).toBe("helm");
    await user.click(screen.getByRole("button", { name: "Clear Ecosystem" }));
    expect(new FormData(form).get("ecosystem")).toBe("");
    expect(new FormData(form).has("ecosystem")).toBe(true);
    expect(input()).not.toHaveAttribute("name");
  });

  it("V18 [CC-36] messages override every string", async () => {
    const onRetry = vi.fn();
    const { user, rerender } = renderWithProviders(
      <Ecosystems
        defaultValue="cargo"
        messages={{
          clearLabel: (f) => `Effacer ${f}`,
          noResults: (q) => `Aucun resultat pour ${q}`,
          showingCount: (s, t) => `${s} sur ${t}`,
        }}
      />,
    );
    expect(
      screen.getByRole("button", { name: "Effacer Ecosystem" }),
    ).toBeInTheDocument();
    await user.click(input());
    await user.clear(input());
    await user.keyboard("zzz");
    expect(
      await screen.findByText("Aucun resultat pour zzz"),
    ).toBeInTheDocument();
    rerender(
      <Ecosystems
        status="error"
        error={{ message: "boom", onRetry }}
        open
        messages={{ errorRetryLabel: "Reessayer" }}
      />,
    );
    expect(
      screen.getByRole("button", { name: "Reessayer" }),
    ).toBeInTheDocument();
  });

  it("V18 [CC-36] recents render under a Recent heading when the input is empty", async () => {
    const { user } = renderWithProviders(
      <Ecosystems
        recents={["helm", "go"]}
        messages={{ recentLabel: "Recent" }}
      />,
    );
    await openWithArrow(user);
    const group = document.querySelector('[data-slot="combobox-group"]')!;
    expect(group).toHaveTextContent("Recent");
    expect(
      within(group as HTMLElement)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Helm", "Go"]);
    // Choosing one is the same as choosing it from the list.
    await user.click(
      within(group as HTMLElement).getByRole("option", { name: "Go" }),
    );
    expect(input()).toHaveValue("Go");
    // Typing hides the group.
    await user.click(input());
    await user.clear(input());
    await user.keyboard("he");
    expect(document.querySelector('[data-slot="combobox-group"]')).toBeNull();
  });

  it("V18 [CC-36] a group renders its label and its items", async () => {
    const { user } = renderWithProviders(
      <Ecosystems
        content={
          <>
            <ComboboxGroup label="Popular">
              {ECOSYSTEMS.slice(0, 7).map((n) => (
                <ComboboxItem key={n} value={n} label={n} />
              ))}
            </ComboboxGroup>
            <ComboboxGroup label="Other">
              {ECOSYSTEMS.slice(7).map((n) => (
                <ComboboxItem key={n} value={n} label={n} />
              ))}
            </ComboboxGroup>
          </>
        }
      />,
    );
    await openWithArrow(user);
    expect(screen.getByRole("group", { name: "Popular" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Other" })).toBeInTheDocument();
    await user.keyboard("zzz");
    expect(screen.queryByRole("group")).toBeNull();
  });

  it("V19 [CC-45] a selected option shows the check and semibold weight in the list", async () => {
    const { user } = renderWithProviders(<Ecosystems defaultValue="helm" />);
    await user.click(input());
    const selected = options().find((o) => o.hasAttribute("data-selected"))!;
    expect(selected).toHaveTextContent("Helm");
    expect(selected.className).toContain("data-[selected]:text-body-strong");
    expect(selected.querySelector("svg")).toBeInTheDocument();
  });

  it("V19 [CC-45] a Field supplies the label, required and the invalid state of the input", async () => {
    const { user } = renderWithProviders(
      <Field required error="Choose an ecosystem">
        <FieldLabel>Ecosystem</FieldLabel>
        <Combobox fieldName="Ecosystem">
          <ComboboxField>
            <ComboboxInput placeholder="Search ecosystems" />
          </ComboboxField>
          <ComboboxContent>
            {ECOSYSTEMS.map((n) => (
              <ComboboxItem key={n} value={n} label={n} />
            ))}
          </ComboboxContent>
        </Combobox>
      </Field>,
    );
    const box = screen.getByRole("combobox", { name: /Ecosystem/ });
    expect(box).toHaveAttribute("aria-required", "true");
    // The error shows after the first blur that finds it (FLD-04).
    await user.click(box);
    await user.tab();
    await waitFor(() => expect(box).toHaveAttribute("aria-invalid", "true"));
    expect(box).toHaveAccessibleDescription("Choose an ecosystem");
    expect(
      document.querySelector('[data-slot="combobox-field"]'),
    ).toHaveAttribute("data-invalid");
  });

  it("V19 [CC-45] jest-axe: closed, open, loading, empty, error, invalid, unavailable", async () => {
    const cases: [string, ReactElement][] = [
      ["closed", <Ecosystems key="1" />],
      [
        "loading",
        <Ecosystems
          key="2"
          variant="remote"
          onSearch={() => { }}
          resultsFor=""
          status="loading"
          open
        />,
      ],
      [
        "empty",
        <Ecosystems
          key="3"
          query="zzz"
          content={[]}
          variant="remote"
          onSearch={() => { }}
          resultsFor=""
          open
        />,
      ],
      [
        "error",
        <Ecosystems
          key="4"
          status="error"
          error={{ message: "boom", onRetry: () => { } }}
          open
        />,
      ],
      ["invalid", <Ecosystems key="5" input={{ invalid: true }} />],
      [
        "unavailable",
        <Ecosystems
          key="6"
          unavailable={{ reason: "Requires upstreams:read" }}
        />,
      ],
      ["disabled", <Ecosystems key="7" disabled />],
    ];
    for (const [name, ui] of cases) {
      const { unmount } = renderWithProviders(ui);
      let results!: Awaited<ReturnType<typeof axe>>;
      await act(async () => {
        results = await axe(document.body);
      });
      expect(results, name).toHaveNoViolations();
      unmount();
    }
    const { user } = renderWithProviders(<Ecosystems />);
    await openWithArrow(user);
    expect(await axe(document.body)).toHaveNoViolations();
  });
});

describe("Combobox sheet presentation", () => {
  it("R-01 [CMB-09] on a coarse pointer the list is a named dialog with its own search input", async () => {
    media = mockMatchMedia({ "(pointer: coarse)": true });
    const { user } = renderWithProviders(<Ecosystems defaultValue="cargo" />);
    // The field shows the committed label and opens the sheet instead of taking text.
    expect(input()).toHaveAttribute("readonly");
    expect(input()).toHaveAttribute("aria-haspopup", "dialog");
    await user.click(input());
    const dialog = await screen.findByRole("dialog", { name: "Ecosystem" });
    const search = within(dialog).getByRole("combobox");
    expect(search).not.toHaveAttribute("readonly");
    expect(search).toHaveValue("Cargo");
    await user.clear(search);
    await user.type(search, "he");
    expect(
      within(dialog)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Helm"]);
    // The mark splits the accessible name of the row, so the option is found by its text.
    await user.click(within(dialog).getByRole("option"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(input()).toHaveValue("Helm");
    await waitFor(() => expect(input()).toHaveFocus());
  });

  it("R-01 [CMB-09] the sheet opens from the keyboard on the field", async () => {
    media = mockMatchMedia({ "(pointer: coarse)": true });
    const { user } = renderWithProviders(<Ecosystems />);
    input().focus();
    await user.keyboard("{ArrowDown}");
    expect(
      await screen.findByRole("dialog", { name: "Ecosystem" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});
