import { describe, expect, it } from "vitest";

// Every runtime dependency is installed up front so parallel component work never edits package.json.
// This proves each one resolves and exposes the entry point the contracts rely on, under React 19 and
// jsdom, so a broken upgrade is caught here and not in the middle of a component.

const radix = [
  "alert-dialog",
  "avatar",
  "checkbox",
  "collapsible",
  "dialog",
  "dropdown-menu",
  "label",
  "popover",
  "portal",
  "progress",
  "radio-group",
  "select",
  "separator",
  "slider",
  "slot",
  "switch",
  "tabs",
  "toast",
  "toggle",
  "tooltip",
  "visually-hidden",
] as const;

describe("dependencies resolve", () => {
  it.each(radix)("@radix-ui/react-%s", async (name) => {
    const mod = (await import(
      /* @vite-ignore */ `@radix-ui/react-${name}`
    )) as Record<string, unknown>;
    expect(Object.keys(mod).length).toBeGreaterThan(0);
  });

  it("cmdk exposes Command", async () => {
    const { Command } = await import("cmdk");
    expect(Command).toBeDefined();
  });

  it("react-day-picker 10 exposes DayPicker", async () => {
    const { DayPicker } = await import("react-day-picker");
    expect(DayPicker).toBeDefined();
  });

  it("@tanstack/react-table 9 and react-virtual expose their hooks", async () => {
    const table = await import("@tanstack/react-table");
    const virtual = await import("@tanstack/react-virtual");
    expect(Object.keys(table).length).toBeGreaterThan(0);
    expect(typeof virtual.useVirtualizer).toBe("function");
  });

  it("shiki creates the css-variables theme the token map maps onto --syn-*", async () => {
    const { createCssVariablesTheme } = await import("shiki/core");
    const theme = createCssVariablesTheme({
      name: "kurra",
      variablePrefix: "--syn-",
    });
    expect(theme.name).toBe("kurra");
    const langs = await import("@shikijs/langs");
    expect(langs).toBeDefined();
    const engine = await import("@shikijs/engine-javascript");
    expect(typeof engine.createJavaScriptRegexEngine).toBe("function");
  });

  it("d3-scale and d3-shape", async () => {
    const { scaleLinear } = await import("d3-scale");
    const { line } = await import("d3-shape");
    expect(scaleLinear().domain([0, 10]).range([0, 100])(5)).toBe(50);
    expect(
      line()([
        [0, 0],
        [1, 1],
      ]),
    ).toMatch(/^M/);
  });
});
