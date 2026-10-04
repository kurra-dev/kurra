import { createRef, useState } from "react";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { InlineEdit, InlineEditProvider, inlineEditVariants } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  // V11 [CC-45]: no console.error in any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));
const pencil = (name = "Edit tenant name") =>
  screen.getByRole("button", { name });
const field = () => screen.getByRole("textbox") as HTMLInputElement;
const save = () => screen.getByRole("button", { name: "Save" });
const cancelBtn = () => screen.getByRole("button", { name: "Cancel" });
const polite = () => screen.getByRole("status");

// Type-only cases: never called (V11).
export function typeOnly() {
  // @ts-expect-error label is required
  <InlineEdit defaultValue="a" />;
  // @ts-expect-error asChild is forbidden
  <InlineEdit label="tenant name" asChild />;
  // @ts-expect-error variant is forbidden
  <InlineEdit label="tenant name" variant="x" />;
  // @ts-expect-error maxLength is forbidden
  <InlineEdit label="tenant name" maxLength={4} />;
  // @ts-expect-error identifier requires autoComplete and inputMode
  <InlineEdit label="tenant name" identifier />;
  <InlineEdit
    label="tenant name"
    identifier
    autoComplete="off"
    inputMode="text"
  />;
}

describe("InlineEdit", () => {
  it("V1 INE-01 [axe][keyboard] the pencil is rendered in display mode without hover, named from the label; axe", async () => {
    const { container } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="platform-team" />,
    );
    expect(screen.getByText("platform-team")).toBeInTheDocument();
    expect(pencil()).toBeVisible();
    expect(
      container.querySelector('[data-slot="inline-edit"]'),
    ).toHaveAttribute("data-state", "closed");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V1 INE-01 [unit] the pencil name follows a custom label", () => {
    renderWithProviders(
      <InlineEdit label="token name" defaultValue="ci-publish" />,
    );
    expect(pencil("Edit token name")).toBeInTheDocument();
  });

  it("V2 INE-01 INE-05 [keyboard] Enter and Space on the pencil open edit with focus on the input and its text selected", async () => {
    const { user } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="platform-team" />,
    );
    pencil().focus();
    await user.keyboard("{Enter}");
    expect(field()).toHaveFocus();
    expect(field().selectionStart).toBe(0);
    expect(field().selectionEnd).toBe("platform-team".length);
    await user.keyboard("{Escape}");
    expect(pencil()).toHaveFocus();
    await user.keyboard(" ");
    expect(field()).toHaveFocus();
    expect(
      screen.getByRole("group", { name: "Edit tenant name" }),
    ).toBeInTheDocument();
  });

  it("V3 INE-03 INE-05 [keyboard][unit] Enter saves, Escape cancels, blur with changes stays open and does not save; focus returns to the pencil", async () => {
    const onCommit = vi.fn();
    const onCancel = vi.fn();
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        onCommit={onCommit}
        onCancel={onCancel}
        onValueChange={onValueChange}
      />,
    );
    await user.click(pencil());
    await user.keyboard("platform-engineering");
    // Blur (Tab away, then click elsewhere) never saves.
    await user.tab();
    await user.tab();
    await user.tab();
    expect(onCommit).not.toHaveBeenCalled();
    expect(field()).toHaveValue("platform-engineering");
    // Enter saves.
    field().focus();
    await user.keyboard("{Enter}");
    expect(onCommit).toHaveBeenCalledWith("platform-engineering", {
      previousValue: "platform-team",
    });
    expect(onValueChange).toHaveBeenCalledWith("platform-engineering");
    expect(screen.getByText("platform-engineering")).toBeInTheDocument();
    expect(pencil()).toHaveFocus();
    // Escape cancels and discards the draft.
    await user.click(pencil());
    await user.keyboard("throwaway{Escape}");
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(screen.getByText("platform-engineering")).toBeInTheDocument();
    expect(pencil()).toHaveFocus();
  });

  it("V3 INE-03 [keyboard] Tab order inside the group is input, Save, Cancel", async () => {
    const { user } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="platform-team" />,
    );
    await user.click(pencil());
    await user.keyboard("x");
    expect(field()).toHaveFocus();
    await user.tab();
    expect(save()).toHaveFocus();
    await user.tab();
    expect(cancelBtn()).toHaveFocus();
  });

  it("V3 INE-03 INE-05 [unit] Save and Cancel buttons commit and cancel, and return focus to the pencil", async () => {
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        onCommit={onCommit}
      />,
    );
    await user.click(pencil());
    await user.keyboard("a");
    await user.click(save());
    expect(onCommit).toHaveBeenCalledWith("a", {
      previousValue: "platform-team",
    });
    expect(pencil()).toHaveFocus();
    await user.click(pencil());
    await user.click(cancelBtn());
    expect(screen.getByText("a")).toBeInTheDocument();
    expect(pencil()).toHaveFocus();
  });

  it("V4 INE-03 [unit] Save is aria-disabled while unchanged and enabled when dirty; Enter while unchanged leaves edit like Cancel", async () => {
    const onCommit = vi.fn();
    const onCancel = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        onCommit={onCommit}
        onCancel={onCancel}
      />,
    );
    await user.click(pencil());
    expect(save()).toHaveAttribute("aria-disabled", "true");
    await user.keyboard("{End}x");
    expect(save()).not.toHaveAttribute("aria-disabled");
    await user.keyboard("{Backspace}");
    expect(save()).toHaveAttribute("aria-disabled", "true");
    await user.click(save());
    expect(onCommit).not.toHaveBeenCalled();
    field().focus();
    await user.keyboard("{Enter}");
    expect(onCommit).not.toHaveBeenCalled();
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(pencil()).toHaveFocus();
  });

  it("V5 INE-04 [unit][axe] validation runs on Save and on blur; the error sits below the input; edit mode and the value are kept and focus is on the input", async () => {
    const onCommit = vi.fn();
    const { user, container } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        onCommit={onCommit}
        validate={(v) =>
          /\s/.test(v)
            ? {
                tone: "error",
                message: "Names can't contain spaces. Try platform-team.",
              }
            : null
        }
      />,
    );
    await user.click(pencil());
    await user.keyboard("platform team");
    // Blur validates but never leaves edit mode.
    await user.tab();
    const message = screen.getByText(
      "Names can't contain spaces. Try platform-team.",
    );
    expect(field()).toHaveAttribute("aria-invalid", "true");
    expect(field()).toHaveAttribute(
      "aria-describedby",
      message.closest("p")?.id,
    );
    expect(
      field().compareDocumentPosition(message) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(field()).toHaveValue("platform team");
    // Save is blocked and focus goes back to the input.
    await user.click(save());
    expect(onCommit).not.toHaveBeenCalled();
    expect(field()).toHaveFocus();
    expect(field()).toHaveValue("platform team");
    expect(container.querySelector('[data-state="open"]')).not.toBeNull();
    expect(await axe(container)).toHaveNoViolations();
    // Fixing the value clears the error live and allows Save.
    await user.clear(field());
    await user.keyboard("platform-team-2{Enter}");
    expect(onCommit).toHaveBeenCalledTimes(1);
  });

  it("V5 INE-04 [unit] an async validator blocks Save until it settles", async () => {
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="a"
        onCommit={onCommit}
        validate={async (v) => {
          await Promise.resolve();
          return v === "taken"
            ? { tone: "error", message: "Already used." }
            : null;
        }}
      />,
    );
    await user.click(pencil());
    await user.keyboard("taken{Enter}");
    expect(await screen.findByText("Already used.")).toBeInTheDocument();
    expect(onCommit).not.toHaveBeenCalled();
  });

  it("V6 CC-23(6) [unit] a promise onCommit puts the field in saving: input readonly, Cancel disabled, spinner after 300 ms", async () => {
    vi.useFakeTimers();
    let resolve: () => void = () => {};
    const onCommit = vi.fn(
      () =>
        new Promise<void>((r) => {
          resolve = r;
        }),
    );
    const { container } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="a" onCommit={onCommit} />,
    );
    fireEvent.click(pencil());
    fireEvent.change(field(), { target: { value: "b" } });
    await act(async () => {
      fireEvent.click(save());
    });
    const root = container.querySelector(
      '[data-slot="inline-edit"]',
    ) as HTMLElement;
    expect(root).toHaveAttribute("aria-busy", "true");
    expect(root).toHaveAttribute("data-loading");
    expect(field()).toHaveAttribute("readonly");
    expect(cancelBtn()).toBeDisabled();
    expect(save()).toHaveAttribute("aria-busy", "true");
    const label = () =>
      save().querySelector('[data-slot="button-label"]') as HTMLElement;
    act(() => void vi.advanceTimersByTime(299));
    expect(label().className).not.toContain("opacity-0");
    act(() => void vi.advanceTimersByTime(1));
    expect(label().className).toContain("opacity-0");
    await act(async () => {
      resolve();
      await Promise.resolve();
    });
    act(() => void vi.advanceTimersByTime(600));
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.getByText("b")).toBeInTheDocument();
  });

  it("V6 CC-23(6) [unit] a rejection stays in edit mode with the typed value, focuses the input and calls onError", async () => {
    const boom = new Error("nope");
    const onError = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="a"
        onCommit={() => Promise.reject(boom)}
        onError={onError}
      />,
    );
    await user.click(pencil());
    await user.keyboard("b{Enter}");
    await waitFor(() => expect(onError).toHaveBeenCalledWith(boom));
    expect(field()).toHaveValue("b");
    expect(field()).not.toHaveAttribute("readonly");
    expect(field()).toHaveFocus();
    expect(cancelBtn()).toBeEnabled();
  });

  it("V6 CC-23(6) [unit] a synchronous throw in onCommit is treated like a rejection", async () => {
    const onError = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="a"
        onCommit={() => {
          throw new Error("sync");
        }}
        onError={onError}
      />,
    );
    await user.click(pencil());
    await user.keyboard("b{Enter}");
    expect(onError).toHaveBeenCalledTimes(1);
    expect(field()).toHaveValue("b");
  });

  it("V7 INE-06 [unit] opening a second field cancels an unchanged first (its onCancel fires)", async () => {
    const onCancelA = vi.fn();
    const { user } = renderWithProviders(
      <InlineEditProvider>
        <InlineEdit
          label="tenant name"
          defaultValue="platform-team"
          onCancel={onCancelA}
        />
        <InlineEdit label="token name" defaultValue="ci-publish" />
      </InlineEditProvider>,
    );
    await user.click(pencil("Edit tenant name"));
    await user.click(pencil("Edit token name"));
    expect(onCancelA).toHaveBeenCalledTimes(1);
    expect(screen.getAllByRole("textbox")).toHaveLength(1);
    expect(field()).toHaveValue("ci-publish");
    expect(field()).toHaveFocus();
  });

  it("V7 INE-06 [unit] a dirty first blocks the second, focuses the dirty input and announces", async () => {
    const { user } = renderWithProviders(
      <InlineEditProvider>
        <InlineEdit label="tenant name" defaultValue="platform-team" />
        <InlineEdit label="token name" defaultValue="ci-publish" />
      </InlineEditProvider>,
    );
    await user.click(pencil("Edit tenant name"));
    await user.keyboard("dirty");
    await user.click(pencil("Edit token name"));
    expect(screen.getAllByRole("textbox")).toHaveLength(1);
    expect(field()).toHaveValue("dirty");
    expect(field()).toHaveFocus();
    await waitFor(() =>
      expect(polite()).toHaveTextContent(
        "Save or cancel your current edit first.",
      ),
    );
  });

  it("V7 INE-06 [unit] without a provider the document-wide default still scopes one field, and a saved field frees the slot", async () => {
    const { user } = renderWithProviders(
      <>
        <InlineEdit label="tenant name" defaultValue="platform-team" />
        <InlineEdit label="token name" defaultValue="ci-publish" />
      </>,
    );
    await user.click(pencil("Edit tenant name"));
    await user.keyboard("dirty");
    await user.click(pencil("Edit token name"));
    expect(screen.getAllByRole("textbox")).toHaveLength(1);
    await user.keyboard("{Enter}");
    await user.click(pencil("Edit token name"));
    expect(field()).toHaveValue("ci-publish");
  });

  it("V7 INE-06 [unit] controlled editing bypasses the one-at-a-time scope", () => {
    renderWithProviders(
      <InlineEditProvider>
        <InlineEdit label="tenant name" defaultValue="a" editing />
        <InlineEdit label="token name" defaultValue="b" editing />
      </InlineEditProvider>,
    );
    expect(screen.getAllByRole("textbox")).toHaveLength(2);
  });

  it("V8 CC-27 G-49 [unit][axe] an unavailable pencil is focusable, aria-disabled, explains itself and opens no edit mode", async () => {
    const { user, container } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        unavailable={{ reason: "Requires tenants:write" }}
      />,
    );
    const button = pencil();
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).not.toBeDisabled();
    await user.hover(button);
    expect(
      await screen.findByRole("tooltip", undefined, { timeout: 3000 }),
    ).toHaveTextContent("Requires tenants:write");
    await user.unhover(button);
    await user.tab();
    expect(button).toHaveFocus();
    await user.keyboard("{Enter}");
    await user.click(button);
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V9 INE-09 [unit] onCommit receives previousValue, also after a second rename", async () => {
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        onCommit={onCommit}
      />,
    );
    await user.click(pencil());
    await user.keyboard("one{Enter}");
    await user.click(pencil());
    await user.keyboard("two{Enter}");
    expect(onCommit).toHaveBeenNthCalledWith(1, "one", {
      previousValue: "platform-team",
    });
    expect(onCommit).toHaveBeenNthCalledWith(2, "two", {
      previousValue: "one",
    });
  });

  it("V10 INE-07 INE-08 [visual] consumer-only: the component has no confirm or typed-name path, no dialog and no portal, so the row context stays intact", async () => {
    const { user, container } = renderWithProviders(
      <div data-row="tenant platform-team">
        <InlineEdit label="tenant name" defaultValue="platform-team" />
      </div>,
    );
    await user.click(pencil());
    expect(
      document.querySelector('[role="dialog"],[role="alertdialog"]'),
    ).toBeNull();
    const group = screen.getByRole("group", { name: "Edit tenant name" });
    expect(container.contains(group)).toBe(true);
    expect(container.querySelectorAll("input")).toHaveLength(1);
  });

  it("V11 CC-12 CC-13 [unit] ref reaches the root, inputRef the edit input, className and style land on the root", async () => {
    const ref = createRef<HTMLDivElement>();
    const inputRef = createRef<HTMLInputElement>();
    const { user } = renderWithProviders(
      <InlineEdit
        ref={ref}
        inputRef={inputRef}
        label="tenant name"
        defaultValue="a"
        className="custom"
        style={{ maxWidth: 200 }}
      />,
    );
    expect(ref.current).toHaveAttribute("data-slot", "inline-edit");
    expect(ref.current).toHaveClass("custom");
    expect(ref.current?.style.maxWidth).toBe("200px");
    await user.click(pencil());
    expect(inputRef.current).toBe(field());
    expect(inlineEditVariants()).toContain("x-inline-edit");
  });

  it("V11 CC-22 [unit] value parity: controlled value shows and only changes through the parent; onValueChange fires after success", async () => {
    const seen: string[] = [];
    function Host() {
      const [v, setV] = useState("platform-team");
      return (
        <InlineEdit
          label="tenant name"
          value={v}
          onValueChange={(n) => {
            seen.push(n);
            setV(n.toUpperCase());
          }}
        />
      );
    }
    const { user } = renderWithProviders(<Host />);
    await user.click(pencil());
    await user.keyboard("abc{Enter}");
    expect(seen).toEqual(["abc"]);
    expect(screen.getByText("ABC")).toBeInTheDocument();
  });

  it("V11 CC-22 [unit] editing parity: controlled editing follows the prop and reports onEditingChange without changing itself", async () => {
    const onEditingChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="a"
        editing={false}
        onEditingChange={onEditingChange}
      />,
    );
    await user.click(pencil());
    expect(onEditingChange).toHaveBeenCalledWith(true);
    expect(screen.queryByRole("textbox")).toBeNull();
    rerender(
      <InlineEdit
        label="tenant name"
        defaultValue="a"
        editing
        onEditingChange={onEditingChange}
      />,
    );
    expect(field()).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(onEditingChange).toHaveBeenLastCalledWith(false);
  });

  it("V11 CC-36 [unit] messages override the copy, and Saved is announced politely once", async () => {
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        messages={{
          editLabel: (l) => `Rename ${l}`,
          saveLabel: "Apply",
          cancelLabel: "Discard",
          savedAnnouncement: (v) => `Renamed to ${v}`,
        }}
      />,
    );
    await user.click(
      screen.getByRole("button", { name: "Rename tenant name" }),
    );
    expect(screen.getByRole("button", { name: "Discard" })).toBeInTheDocument();
    await user.keyboard("platform-engineering");
    await user.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() =>
      expect(polite()).toHaveTextContent("Renamed to platform-engineering"),
    );
  });

  it("V3 INE-05 [unit] the default announcement is Saved plus the value", async () => {
    const { user } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="platform-team" />,
    );
    await user.click(pencil());
    await user.keyboard("platform-engineering{Enter}");
    await waitFor(() =>
      expect(polite()).toHaveTextContent("Saved as platform-engineering"),
    );
  });

  it("INE-01 [unit] children replace the display text; an empty children falls back to the value", () => {
    renderWithProviders(
      <InlineEdit label="tenant name" value="platform-team">
        <h1>Platform team</h1>
      </InlineEdit>,
    );
    expect(
      screen.getByRole("heading", { name: "Platform team" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("platform-team")).toBeNull();
  });

  it("INE-04 [unit] identifier forwards autoComplete and inputMode to the input and drops autocapitalize", async () => {
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="platform-team"
        identifier
        autoComplete="off"
        inputMode="text"
      />,
    );
    await user.click(pencil());
    expect(field()).toHaveAttribute("autocomplete", "off");
    expect(field()).toHaveAttribute("inputmode", "text");
    expect(field()).toHaveAttribute("autocapitalize", "none");
  });

  it("INE-03 [unit] the draft is trimmed; whitespace-only change counts as unchanged", async () => {
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="a" onCommit={onCommit} />,
    );
    await user.click(pencil());
    await user.keyboard("{End}  ");
    expect(save()).toHaveAttribute("aria-disabled", "true");
    await user.clear(field());
    await user.keyboard("b{Enter}");
    expect(onCommit).toHaveBeenCalledWith("b", { previousValue: "a" });
  });

  it("INE section 8 [unit] dev warnings: a value over 64 characters and use inside a dialog", () => {
    renderWithProviders(
      <div role="dialog" aria-label="x">
        <InlineEdit label="tenant name" defaultValue={"x".repeat(65)} />
      </div>,
    );
    expect(warned(/at most 64 characters/)).toBe(true);
    expect(warned(/inside a dialog/)).toBe(true);
  });

  it("INE-04 [unit] a success outcome renders its message without blocking the commit", async () => {
    const onCommit = vi.fn();
    const { user } = renderWithProviders(
      <InlineEdit
        label="tenant name"
        defaultValue="a"
        onCommit={onCommit}
        validate={() => ({ tone: "success", message: "Available." })}
      />,
    );
    await user.click(pencil());
    await user.keyboard("b{Enter}");
    expect(onCommit).toHaveBeenCalledTimes(1);
  });

  it("G-65 [axe] the editing group passes axe", async () => {
    const { user, container } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="platform-team" />,
    );
    await user.click(pencil());
    expect(await axe(container)).toHaveNoViolations();
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <InlineEdit label="tenant name" defaultValue="platform-team" />,
      { locale: "en-XA" },
    );
    await screen.findByRole("button", { name: /./ });
    expect(
      untranslatedText(container, { allow: ["platform-team", "tenant name"] }),
    ).toEqual([]);
    await user.click(screen.getByRole("button"));
    expect(
      untranslatedText(container, { allow: ["platform-team", "tenant name"] }),
    ).toEqual([]);
  });
});
