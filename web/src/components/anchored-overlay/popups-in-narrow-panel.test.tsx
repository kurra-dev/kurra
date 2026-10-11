import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";

import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";
import { renderWithProviders } from "@/test/render";

import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "../combobox";
import { DateTimePicker } from "../datetime-picker";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "../dropdown-menu";
import { MultiSelect } from "../multi-select";
import {
  Popover,
  PopoverBody,
  PopoverContent,
  PopoverTrigger,
} from "../popover";
import { Select, SelectContent, SelectItem, SelectTrigger } from "../select";
import { Tooltip, TooltipContent, TooltipTrigger } from "../tooltip";

// Popups opened inside a narrow panel (drawer, dialog) keep their anchored presentation:
// only the pointer type or the page (overlay root) width chooses the sheet.

const realGetComputedStyle = window.getComputedStyle.bind(window);
let media: ReturnType<typeof mockMatchMedia>;
let ro: ReturnType<typeof mockResizeObserver>;

beforeEach(() => {
  // Radix Select needs these in jsdom.
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
  Element.prototype.scrollIntoView ??= () => {};
  media = mockMatchMedia();
  ro = mockResizeObserver();
  vi.spyOn(window, "getComputedStyle").mockImplementation((el: Element) => {
    const base = realGetComputedStyle(el);
    return new Proxy(base, {
      get(target, prop) {
        if (prop === "containerName")
          return el.getAttribute("data-cname") ?? "";
        if (prop === "containerType")
          return el.hasAttribute("data-cname") ? "inline-size" : "normal";
        const v = Reflect.get(target, prop);
        return typeof v === "function" ? v.bind(target) : v;
      },
    });
  });
});
afterEach(() => {
  cleanup();
  media.restore();
  ro.restore();
  vi.restoreAllMocks();
});

/** Page-wide `vp` (the overlay root) around a nested `vp` panel body of the given width. */
function inPanel(ui: ReactElement, panelWidth: number, pageWidth = 1440) {
  const view = renderWithProviders(
    <div data-cname="vp" data-testid="page">
      <div data-cname="vp" data-testid="panel">
        {ui}
      </div>
    </div>,
  );
  const page = screen.getByTestId("page");
  const panel = screen.getByTestId("panel");
  vi.spyOn(page, "getBoundingClientRect").mockReturnValue({
    width: pageWidth,
  } as DOMRect);
  vi.spyOn(panel, "getBoundingClientRect").mockReturnValue({
    width: panelWidth,
  } as DOMRect);
  ro.fire(page, { width: pageWidth });
  ro.fire(panel, { width: panelWidth });
  return view;
}

const isSheet = () => document.querySelector('[class*="rounded-t-sheet"]');
const isAnchored = () =>
  document.querySelector("[data-radix-popper-content-wrapper]");

type Case = {
  name: string;
  ui: () => ReactElement;
  open: (view: ReturnType<typeof inPanel>) => Promise<void>;
};

const cases: Case[] = [
  {
    name: "Select",
    ui: () => (
      <Select>
        <SelectTrigger aria-label="Role" />
        <SelectContent>
          <SelectItem value="a">Alpha</SelectItem>
          <SelectItem value="b">Beta</SelectItem>
        </SelectContent>
      </Select>
    ),
    open: async (v) => {
      await v.user.click(screen.getByRole("combobox", { name: "Role" }));
    },
  },
  {
    name: "MultiSelect",
    ui: () => (
      <MultiSelect
        aria-label="Registries"
        options={[
          { value: "a", label: "Alpha" },
          { value: "b", label: "Beta" },
        ]}
      />
    ),
    open: async (v) => {
      await v.user.click(screen.getByRole("combobox", { name: "Registries" }));
    },
  },
  {
    name: "Combobox",
    ui: () => (
      <Combobox fieldName="Ecosystem">
        <ComboboxField>
          <ComboboxInput aria-label="Ecosystem" />
        </ComboboxField>
        <ComboboxContent>
          <ComboboxItem value="npm" label="npm" />
          <ComboboxItem value="pypi" label="pypi" />
        </ComboboxContent>
      </Combobox>
    ),
    open: async (v) => {
      await v.user.click(screen.getByRole("combobox", { name: "Ecosystem" }));
    },
  },
  {
    name: "DropdownMenu (more than four items)",
    ui: () => (
      <DropdownMenu>
        <DropdownMenuTrigger>Open</DropdownMenuTrigger>
        <DropdownMenuContent aria-label="Actions">
          {Array.from({ length: 6 }, (_, i) => (
            <DropdownMenuItem key={i}>{`Item ${i + 1}`}</DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
    ),
    open: async (v) => {
      await v.user.click(screen.getByRole("button", { name: "Open" }));
    },
  },
  {
    name: "DateTimePicker",
    ui: () => <DateTimePicker aria-label="Expires" now={() => new Date(0)} />,
    open: async (v) => {
      await v.user.click(screen.getByRole("button", { name: "Open calendar" }));
    },
  },
  {
    name: "Popover",
    ui: () => (
      <Popover>
        <PopoverTrigger asChild>
          <button type="button">Details</button>
        </PopoverTrigger>
        <PopoverContent aria-label="Details">
          <PopoverBody>Body</PopoverBody>
        </PopoverContent>
      </Popover>
    ),
    open: async (v) => {
      await v.user.click(screen.getByRole("button", { name: "Details" }));
    },
  },
];

// Select renders the native control on a coarse pointer and Popover is always anchored.
const sheetable = cases.filter(
  (c) => c.name !== "Select" && c.name !== "Popover",
);

describe("popups inside a narrow panel (R-01)", () => {
  for (const width of [480, 360]) {
    describe(`${width}px panel, fine pointer`, () => {
      it.each(cases)("$name stays anchored", async ({ ui, open }) => {
        const view = inPanel(ui(), width);
        await open(view);
        await waitFor(() => expect(isAnchored()).not.toBeNull());
        expect(isSheet()).toBeNull();
      });

      it("Tooltip stays anchored", async () => {
        const view = inPanel(
          <Tooltip kind="name">
            <TooltipTrigger>
              <button type="button" aria-label="Copy">
                C
              </button>
            </TooltipTrigger>
            <TooltipContent>Copy install command</TooltipContent>
          </Tooltip>,
          width,
        );
        await view.user.hover(screen.getByRole("button", { name: "Copy" }));
        expect(await screen.findByRole("tooltip")).toBeInTheDocument();
        expect(isSheet()).toBeNull();
      });
    });
  }

  describe("coarse pointer", () => {
    it.each(sheetable)("$name opens as a sheet", async ({ ui, open }) => {
      media.set("(pointer: coarse)", true);
      const view = inPanel(ui(), 480);
      await open(view);
      await waitFor(() => expect(isSheet()).not.toBeNull());
      expect(isAnchored()).toBeNull();
    });

    it("Select is the native control, never an anchored list", () => {
      media.set("(pointer: coarse)", true);
      inPanel(cases[0]!.ui(), 480);
      expect(
        document.querySelector('[data-slot="select-native"]'),
      ).not.toBeNull();
    });
  });

  describe("narrow page", () => {
    it.each(sheetable)(
      "$name opens as a sheet when the page itself is under 480",
      async ({ ui, open }) => {
        const view = inPanel(ui(), 360, 400);
        await open(view);
        await waitFor(() => expect(isSheet()).not.toBeNull());
      },
    );
  });
});
