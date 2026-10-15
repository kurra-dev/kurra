import { createRef, useState } from "react";
import { fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { AffixInput } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // CC-45: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const input = () => screen.getByRole("textbox");
const leadingEl = (c: HTMLElement) =>
  c.querySelector('[data-slot="affix-input-leading"]') as HTMLElement;
const trailingEl = (c: HTMLElement) =>
  c.querySelector('[data-slot="affix-input-trailing"]') as HTMLElement;

// Type-only cases: never called (V4).
export function typeOnly() {
  // @ts-expect-error trailing with copyable is forbidden
  <AffixInput aria-label="a" trailing="days" copyable />;
  // @ts-expect-error a leading node is forbidden
  <AffixInput aria-label="a" leading={<b>x</b>} />;
  // @ts-expect-error asChild is forbidden
  <AffixInput aria-label="a" asChild />;
  // @ts-expect-error type is forbidden
  <AffixInput aria-label="a" type="password" />;
  // @ts-expect-error identifier needs autoComplete and inputMode
  <AffixInput aria-label="a" identifier />;
  <AffixInput aria-label="a" leading="https://" trailing="/v1" />;
  <AffixInput aria-label="a" copyable />;
}

describe("AffixInput", () => {
  it("V1 CC-12 CC-13 R-09 CC-22 CC-25: ref reaches the input, className the box, inputClassName the input, parity, FormData excludes the affix", async () => {
    const ref = createRef<HTMLInputElement>();
    const { container, user } = renderWithProviders(
      <form aria-label="f">
        <AffixInput
          ref={ref}
          name="host"
          aria-label="Upstream URL"
          leading="https://"
          className="box-x"
          inputClassName="in-x"
          style={{ width: 300 }}
        />
      </form>,
    );
    expect(ref.current).toBe(input());
    const box = container.querySelector(
      '[data-slot="text-input"]',
    ) as HTMLElement;
    expect(box).toHaveClass("box-x");
    expect(box.className.endsWith("box-x")).toBe(true);
    expect(box.style.width).toBe("300px");
    expect(input()).toHaveClass("in-x");
    expect(input()).not.toHaveClass("box-x");
    await user.type(input(), "registry.npmjs.org");
    const data = new FormData(screen.getByRole("form") as HTMLFormElement);
    expect(data.get("host")).toBe("registry.npmjs.org");
  });

  it("V1 CC-22: controlled parity, the value excludes the affix", async () => {
    function Controlled() {
      const [v, setV] = useState("a");
      return (
        <AffixInput
          aria-label="Controlled"
          leading="https://"
          value={v}
          onValueChange={setV}
        />
      );
    }
    const { user } = renderWithProviders(<Controlled />);
    const c = screen.getByRole("textbox", { name: "Controlled" });
    await user.type(c, "bc");
    expect(c).toHaveValue("abc");
  });

  it("V2 AFX-02 [axe][unit]: affix ids join describedby after the help, the affix is not hidden and is read", () => {
    const { container } = renderWithProviders(
      <Field>
        <FieldLabel>Upstream URL</FieldLabel>
        <AffixInput leading="https://" trailing="/v1" />
        <FieldDescription>The registry host.</FieldDescription>
      </Field>,
    );
    const el = input();
    const ids = (el.getAttribute("aria-describedby") ?? "").split(" ");
    const lead = leadingEl(container);
    const trail = trailingEl(container);
    expect(ids).toContain(lead.id);
    expect(ids).toContain(trail.id);
    // The description comes first, then leading, then trailing.
    expect(ids.indexOf(lead.id)).toBeGreaterThan(0);
    expect(ids.indexOf(lead.id)).toBeLessThan(ids.indexOf(trail.id));
    expect(lead).not.toHaveAttribute("aria-hidden");
    expect(el).toHaveAccessibleDescription("The registry host. https:// /v1");
  });

  it("V2 AFX-02: a consumer aria-describedby follows the affix ids and the field error is linked to the input", () => {
    renderWithProviders(
      <>
        <p id="x">Help</p>
        <AffixInput
          aria-label="Days"
          trailing="days"
          aria-describedby="x"
          invalid
        />
      </>,
    );
    expect(input()).toHaveAccessibleDescription("days Help");
    expect(input()).toHaveAttribute("aria-invalid", "true");
    expect(
      document.querySelector('[data-slot="text-input"]'),
    ).not.toHaveAttribute("aria-invalid");
  });

  it("V3 AFX-03 [unit]: pasting a full URL strips the leading text, case-insensitively, and inserts at the caret", async () => {
    const { user } = renderWithProviders(
      <AffixInput aria-label="Upstream URL" leading="https://" />,
    );
    await user.click(input());
    await user.paste("https://registry.npmjs.org");
    expect(input()).toHaveValue("registry.npmjs.org");
    await user.clear(input());
    await user.paste("HTTPS://Registry.npmjs.org");
    expect(input()).toHaveValue("Registry.npmjs.org");
    await user.clear(input());
    await user.paste("registry.npmjs.org");
    expect(input()).toHaveValue("registry.npmjs.org");
  });

  it("V3 AFX-03: a controlled field receives the stripped value; consumer preventDefault wins", async () => {
    const seen: string[] = [];
    const { user, unmount } = renderWithProviders(
      <AffixInput
        aria-label="Upstream URL"
        leading="https://"
        onValueChange={(v) => seen.push(v)}
      />,
    );
    await user.click(input());
    await user.paste("https://a.io");
    expect(seen.at(-1)).toBe("a.io");
    unmount();

    renderWithProviders(
      <AffixInput
        aria-label="Upstream URL"
        leading="https://"
        onPaste={(e) => e.preventDefault()}
      />,
    );
    fireEvent.paste(input(), {
      clipboardData: { getData: () => "https://a.io" },
    });
    expect(input()).toHaveValue("");
  });

  it("V3 AFX-03: a read-only field does not take a paste", () => {
    renderWithProviders(
      <AffixInput
        aria-label="U"
        leading="https://"
        defaultValue="x"
        readOnly
      />,
    );
    fireEvent.paste(input(), {
      clipboardData: { getData: () => "https://a.io" },
    });
    expect(input()).toHaveValue("x");
  });

  it("an affix over 12 characters, on either side, does not warn and wraps instead of holding one line", () => {
    const { container } = renderWithProviders(
      <AffixInput
        aria-label="A"
        leading="https://localhost:8080/npm/"
        trailing=".registry.example.com"
      />,
    );
    expect(warns).not.toHaveBeenCalled();
    for (const el of [leadingEl(container), trailingEl(container)]) {
      expect(el).toHaveClass("min-w-0", "break-all");
      expect(el).not.toHaveClass("whitespace-nowrap");
    }
  });

  it("an affix of 12 characters or fewer stays on one line; one affix per side renders at most two segments", () => {
    const { container } = renderWithProviders(
      <AffixInput aria-label="A" leading="123456789012" trailing="days" />,
    );
    expect(warns).not.toHaveBeenCalled();
    expect(leadingEl(container)).toHaveClass("shrink-0", "whitespace-nowrap");
    expect(trailingEl(container)).toHaveClass("shrink-0", "whitespace-nowrap");
    expect(
      container.querySelectorAll('[data-slot^="affix-input-"]'),
    ).toHaveLength(2);
  });

  it("V5 AFX-05 [axe][unit]: copyable renders the Copy control, named, after the input in the tab order", async () => {
    const { user, container } = renderWithProviders(
      <AffixInput
        aria-label="Upstream URL"
        leading="https://"
        defaultValue="registry.npmjs.org"
        readOnly
        copyable
        copyNoun="upstream URL"
      />,
    );
    const btn = screen.getByRole("button", { name: "Copy upstream URL" });
    expect(btn).toHaveAttribute("data-slot", "copy-control");
    expect(trailingEl(container)).toBeNull();
    await user.tab();
    expect(input()).toHaveFocus();
    await user.tab();
    expect(btn).toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 AFX-05: Copy copies the current value without the affix; the name falls back to aria-label", async () => {
    const write = vi.fn().mockResolvedValue(undefined);
    const { user } = renderWithProviders(
      <AffixInput
        aria-label="Upstream URL"
        leading="https://"
        defaultValue="registry.npmjs.org"
        copyable
      />,
    );
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: write },
    });
    await user.type(input(), "/x");
    await user.click(screen.getByRole("button", { name: "Copy Upstream URL" }));
    expect(write).toHaveBeenCalledWith("registry.npmjs.org/x");
  });

  it("V5 CC-36: the fallback Copy name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <Field>
        <FieldLabel>Upstream URL</FieldLabel>
        <AffixInput
          leading="https://"
          defaultValue="registry.npmjs.org"
          copyable
        />
      </Field>,
      { locale: "en-XA" },
    );
    await screen.findByRole("button");
    expect(
      untranslatedText(container, {
        allow: ["Upstream URL", "https://", "registry.npmjs.org"],
      }),
    ).toEqual([]);
  });

  it("V6 AFX-07 [unit]: identifier applies the mono class to the input and the segments", () => {
    const { container } = renderWithProviders(
      <AffixInput
        aria-label="U"
        leading="https://"
        trailing="/v1"
        identifier
        autoComplete="off"
        inputMode="url"
      />,
    );
    expect(input()).toHaveClass("text-mono");
    expect(leadingEl(container)).toHaveClass("text-mono");
    expect(trailingEl(container)).toHaveClass("text-mono");
    expect(input()).toHaveAttribute("spellcheck", "false");
  });

  it("V6 AFX-07: without identifier the segments use the body face", () => {
    const { container } = renderWithProviders(
      <AffixInput aria-label="U" trailing="days" />,
    );
    expect(trailingEl(container)).toHaveClass("text-body");
    expect(trailingEl(container)).not.toHaveClass("text-mono");
  });

  it("V7 CC-27: unavailable blocks edits and keeps Copy focusable", async () => {
    const { user } = renderWithProviders(
      <AffixInput
        aria-label="U"
        defaultValue="abc"
        copyable
        unavailable={{ reason: "Requires upstreams:write" }}
      />,
    );
    expect(input()).toHaveAttribute("readonly");
    await user.type(input(), "zzz");
    expect(input()).toHaveValue("abc");
    const btn = screen.getByRole("button", { name: /Copy/ });
    btn.focus();
    expect(btn).toHaveFocus();
  });

  it("clicking a segment focuses the input", async () => {
    const { user, container } = renderWithProviders(
      <AffixInput aria-label="U" leading="https://" trailing="/v1" />,
    );
    await user.click(leadingEl(container));
    expect(input()).toHaveFocus();
    input().blur();
    await user.click(trailingEl(container));
    expect(input()).toHaveFocus();
  });

  it("segments carry the group slots and the box overflow is clipped", () => {
    const { container } = renderWithProviders(
      <AffixInput aria-label="U" leading="https://" />,
    );
    expect(leadingEl(container)).toBeInTheDocument();
    expect(container.querySelector('[data-slot="text-input"]')).toHaveClass(
      "overflow-hidden",
    );
  });

  it("Field integration: the label names the input, disabled and required come from the field", () => {
    renderWithProviders(
      <Field disabled required>
        <FieldLabel>Upstream URL</FieldLabel>
        <AffixInput leading="https://" />
      </Field>,
    );
    const el = screen.getByRole("textbox", { name: /Upstream URL/ });
    expect(el).toBeDisabled();
    expect(el).toBeRequired();
  });

  it("V8 CC-45: axe in default, error, disabled and copyable", async () => {
    for (const ui of [
      <AffixInput key="d" aria-label="U" leading="https://" />,
      <AffixInput key="e" aria-label="U" leading="https://" invalid />,
      <AffixInput key="x" aria-label="U" leading="https://" disabled />,
      <AffixInput key="c" aria-label="U" defaultValue="a" readOnly copyable />,
    ]) {
      const { container, unmount } = renderWithProviders(ui);
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });
});
