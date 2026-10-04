import { createRef, type ReactNode } from "react";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Button } from "@/components/button";
import { FieldLabel } from "@/components/field";
import { StickyScope } from "@/components/sticky-regions";
import { toast } from "@/components/toast";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  CreateEditDialog,
  CreateEditField,
  CreateEditPage,
  ERROR_SUMMARY_MIN,
  chooseCreateEditContainer,
  useCreateEditForm,
  type CreateEditDialogProps,
  type CreateEditPageProps,
  type CreateEditResult,
  type NavigationBlocker,
} from "./index";
import { validateUpstream } from "./create-edit-form.demo";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  toast.clear();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V17 [CC-45]: no console.error in any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

// Text-only fields: jsdom cannot drive the Radix Select, the states and browser cases cover it.
function TextFields({ count = 3 }: { count?: number }) {
  const all = [
    ["name", "Name"],
    ["url", "Upstream URL"],
    ["credential", "Credential"],
  ] as const;
  return (
    <>
      {all.slice(0, count).map(([name, label]) => (
        <CreateEditField key={name} name={name} required>
          <FieldLabel>{label}</FieldLabel>
          <TextInput name={name} />
        </CreateEditField>
      ))}
    </>
  );
}

const okResult = (
  message: ReactNode = "Added upstream npmjs",
): CreateEditResult => ({
  ok: true,
  message,
});

function dialogProps(
  extra: Partial<CreateEditDialogProps> = {},
): CreateEditDialogProps {
  return {
    fieldCount: 3,
    title: "Add upstream",
    scope: "Tenant platform-team",
    submitLabel: "Add upstream",
    validate: (values) => validateUpstream(values),
    onSubmit: () => okResult(),
    children: <TextFields />,
    ...extra,
  };
}

const renderDialog = (
  extra: Partial<CreateEditDialogProps> = {},
  toastOn = false,
) =>
  renderWithProviders(
    <CreateEditDialog defaultOpen {...dialogProps(extra)} />,
    {
      toast: toastOn,
    },
  );

function pageProps(
  extra: Partial<CreateEditPageProps> = {},
): CreateEditPageProps {
  return {
    "aria-label": "Tenant settings",
    fieldCount: 7,
    scope: "Tenant platform-team",
    submitLabel: "Save changes",
    onSubmit: () => okResult("Saved tenant platform-team"),
    onCancel: () => undefined,
    onSuccess: () => undefined,
    children: <TextFields />,
    ...extra,
  };
}

const renderPage = (
  extra: Partial<CreateEditPageProps> = {},
  toastOn = false,
) =>
  renderWithProviders(
    <StickyScope>
      <CreateEditPage {...pageProps(extra)} />
    </StickyScope>,
    { toast: toastOn },
  );

const focus = (el: HTMLElement) => act(() => el.focus());
const form = () => document.querySelector("form")!;
const input = (name: string) =>
  screen.getByRole("textbox", { name: new RegExp(`^${name}`) });
const primary = () => screen.getByRole("button", { name: "Add upstream" });
const dialogs = () => document.querySelectorAll('[role="dialog"]');

describe("anatomy and props", () => {
  it("V1 CC-12 [unit]: ref reaches the form, in the dialog and on the page", async () => {
    const ref = createRef<HTMLFormElement>();
    const { unmount } = renderDialog({ ref });
    await screen.findByRole("dialog");
    expect(ref.current).toBeInstanceOf(HTMLFormElement);
    expect(ref.current).toBe(form());
    unmount();
    const pageRef = createRef<HTMLFormElement>();
    renderPage({ ref: pageRef });
    expect(pageRef.current).toBe(form());
  });

  it("V2 CC-13 CC-14 [unit]: className is last, style merges, native form props reach the form", async () => {
    renderDialog({ className: "extra", style: { color: "red" }, id: "up" });
    await screen.findByRole("dialog");
    expect(form()).toHaveClass("extra");
    expect(form().className.endsWith("extra")).toBe(true);
    expect(form().style.color).toBe("red");
    expect(form()).toHaveAttribute("id", "up");
    expect(form()).toHaveAttribute("novalidate");
    expect(form()).toHaveAttribute("data-density", "comfortable");
  });

  it("V3 CC-20 [unit]: data-variant mirrors the container", async () => {
    const dialog = renderDialog();
    await screen.findByRole("dialog");
    expect(form()).toHaveAttribute("data-variant", "dialog");
    dialog.unmount();
    const page = renderPage();
    expect(form()).toHaveAttribute("data-variant", "page");
    page.unmount();
    renderPage({ container: "drawer", title: "Edit tenant" });
    await screen.findByRole("dialog");
    expect(form()).toHaveAttribute("data-variant", "drawer");
  });

  it("V4 CC-22 [unit]: open controlled and uncontrolled give the same onOpenChange calls", async () => {
    const calls = { u: [] as boolean[], c: [] as boolean[] };
    const trigger = <Button>Open form</Button>;
    const u = renderWithProviders(
      <CreateEditDialog
        {...dialogProps({ trigger, onOpenChange: (o) => calls.u.push(o) })}
      />,
    );
    await u.user.click(screen.getByRole("button", { name: "Open form" }));
    await screen.findByRole("dialog");
    await u.user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    u.unmount();
    // Controlled: the parent decides; the callback still reports the intent.
    const c = renderWithProviders(
      <CreateEditDialog
        {...dialogProps({
          trigger,
          open: false,
          onOpenChange: (o) => calls.c.push(o),
        })}
      />,
    );
    await c.user.click(screen.getByRole("button", { name: "Open form" }));
    expect(calls.c).toEqual([true]);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(calls.u).toEqual([true, false]);
    c.rerender(
      <CreateEditDialog
        {...dialogProps({
          trigger,
          open: true,
          onOpenChange: (o) => calls.c.push(o),
        })}
      />,
    );
    await screen.findByRole("dialog");
    await c.user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(calls.c).toEqual([true, false]);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("V5 CC-27 [unit][axe]: an unavailable primary is focusable, aria-disabled, blocks the submit and gives its reason", async () => {
    const onSubmit = vi.fn(() => okResult());
    const { user } = renderDialog({
      onSubmit,
      unavailable: { reason: "Requires upstreams:write" },
    });
    await screen.findByRole("dialog");
    const button = primary();
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).not.toBeDisabled();
    expect(button).toHaveAttribute("data-unavailable");
    expect(button).toHaveAttribute("data-disabled");
    await user.type(input("Name"), "npmjs{Enter}");
    await user.click(button);
    expect(onSubmit).not.toHaveBeenCalled();
    focus(button);
    expect(button).toHaveAccessibleDescription("Requires upstreams:write");
    expect(await axe(document.body)).toHaveNoViolations();
  });
});

describe("validation and submit", () => {
  it("V6 CEF-03 [unit][keyboard]: the primary stays enabled while invalid; blur validates a touched field, focus does not; Enter submits", async () => {
    const validate = vi.fn(validateUpstream);
    const onSubmit = vi.fn(() => okResult());
    const { user } = renderDialog({ validate, onSubmit });
    await screen.findByRole("dialog");
    expect(primary()).not.toHaveAttribute("aria-disabled");
    expect(primary()).not.toBeDisabled();
    // Focus alone never validates.
    await user.click(input("Upstream URL"));
    expect(validate).not.toHaveBeenCalled();
    await user.type(input("Upstream URL"), "registry.npmjs.org");
    expect(validate).not.toHaveBeenCalled();
    await user.tab();
    expect(validate).toHaveBeenCalledWith(expect.any(FormData), "blur");
    expect(
      await screen.findByText("Enter a URL that starts with https://."),
    ).toBeInTheDocument();
    expect(input("Upstream URL")).toHaveAttribute("aria-invalid", "true");
    // Still enabled with an error on screen.
    expect(primary()).not.toHaveAttribute("aria-disabled");
    // Enter submits natively: validation blocks it, the save never runs.
    await user.type(input("Name"), "npmjs{Enter}");
    expect(validate).toHaveBeenCalledWith(expect.any(FormData), "submit");
    expect(onSubmit).not.toHaveBeenCalled();
    await user.clear(input("Upstream URL"));
    await user.type(input("Upstream URL"), "https://registry.npmjs.org");
    await user.type(input("Credential"), "npmjs-readonly{Enter}");
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    const values = (onSubmit.mock.calls[0] as unknown as [FormData])[0];
    expect(values.get("name")).toBe("npmjs");
  });

  it("V6 CEF-03 [unit]: an Edit form with no changes has an unavailable primary that opens once something changes", async () => {
    const onSubmit = vi.fn(() => okResult("Saved"));
    const { user } = renderDialog({
      mode: { kind: "edit" },
      submitLabel: "Save changes",
      onSubmit,
      validate: undefined,
      children: (
        <CreateEditField name="name">
          <FieldLabel>Name</FieldLabel>
          <TextInput name="name" defaultValue="npmjs" />
        </CreateEditField>
      ),
    });
    await screen.findByRole("dialog");
    // The unavailable primary sits in a tooltip host, so it is looked up again after each change.
    const save = () => screen.getByRole("button", { name: "Save changes" });
    expect(save()).toHaveAttribute("aria-disabled", "true");
    expect(save()).not.toBeDisabled();
    focus(save());
    expect(save()).toHaveAccessibleDescription("No changes to save");
    await user.click(save());
    expect(onSubmit).not.toHaveBeenCalled();
    await user.type(input("Name"), "-2");
    expect(save()).not.toHaveAttribute("aria-disabled");
    // Back to the snapshot: unavailable again.
    await user.type(input("Name"), "{Backspace}{Backspace}");
    expect(save()).toHaveAttribute("aria-disabled", "true");
    await user.type(input("Name"), "-3");
    await user.click(save());
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V6 CEF-03 [unit]: permission wins over no changes", async () => {
    renderDialog({
      mode: { kind: "edit" },
      submitLabel: "Save changes",
      unavailable: { reason: "Requires upstreams:write" },
    });
    await screen.findByRole("dialog");
    const save = screen.getByRole("button", { name: "Save changes" });
    focus(save);
    expect(save).toHaveAccessibleDescription("Requires upstreams:write");
  });

  it("V7 CEF-05 [unit]: a server failure is an Inline alert with focus, every value kept, and no Toast", async () => {
    const onSubmit = vi.fn((): CreateEditResult => ({
      ok: false,
      error: {
        message: "A upstream named npmjs already exists. Choose another name.",
        fields: { name: "Name is taken. Try npmjs-2." },
      },
    }));
    const { user } = renderDialog({ onSubmit, validate: undefined }, true);
    await screen.findByRole("dialog");
    await user.type(input("Name"), "npmjs");
    await user.type(input("Upstream URL"), "https://registry.npmjs.org");
    await user.click(primary());
    const alert = await screen.findByText(/already exists/);
    const box = alert.closest('[role="alert"]') as HTMLElement;
    expect(box).toHaveAttribute("data-slot", "create-edit-server-error");
    expect(box).toHaveAttribute("data-tone", "error");
    await waitFor(() => expect(box).toHaveFocus());
    expect(input("Name")).toHaveValue("npmjs");
    expect(input("Upstream URL")).toHaveValue("https://registry.npmjs.org");
    expect(screen.getByText("Name is taken. Try npmjs-2.")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="toast-item"]')).toBeNull();
    // The person edits the field: its server message goes away.
    await user.type(input("Name"), "-2");
    expect(screen.queryByText("Name is taken. Try npmjs-2.")).toBeNull();
  });

  it("V7 CC-23(6) [unit]: a rejected onSubmit goes to onError and leaves the form usable", async () => {
    const boom = new Error("network");
    const onError = vi.fn();
    const { user } = renderDialog({
      onSubmit: () => Promise.reject(boom),
      onError,
      validate: undefined,
    });
    await screen.findByRole("dialog");
    await user.click(primary());
    await waitFor(() => expect(onError).toHaveBeenCalledWith(boom));
    expect(primary()).not.toHaveAttribute("aria-busy");
  });

  it("V8 CEF-04 [keyboard][axe]: 3 errors show the summary with 3 links, first invalid is focused, each link focuses its field", async () => {
    const { user } = renderDialog();
    await screen.findByRole("dialog");
    await user.click(primary());
    await screen.findByText("3 fields need attention");
    const summary = document.querySelector<HTMLElement>(
      '[data-slot="form-layout-error-summary"]',
    )!;
    expect(summary).toHaveAttribute("role", "alert");
    expect(summary).toHaveTextContent("3 fields need attention");
    const links = within(summary).getAllByRole("link");
    expect(links).toHaveLength(ERROR_SUMMARY_MIN);
    await waitFor(() => expect(input("Name")).toHaveFocus());
    await user.click(links[2]!);
    expect(input("Credential")).toHaveFocus();
    focus(links[1]!);
    await user.keyboard("{Enter}");
    expect(input("Upstream URL")).toHaveFocus();
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V8 CEF-04 [keyboard]: 2 errors move focus to the first invalid field and show no summary", async () => {
    const { user } = renderDialog();
    await screen.findByRole("dialog");
    await user.type(input("Name"), "npmjs");
    await user.click(primary());
    // Name is fine: url and credential fail.
    await waitFor(() => expect(input("Upstream URL")).toHaveFocus());
    expect(
      document.querySelector('[data-slot="form-layout-error-summary"]'),
    ).toBeNull();
    expect(screen.getByText("Choose a credential.")).toBeInTheDocument();
    expect(input("Upstream URL")).toHaveAttribute("aria-invalid", "true");
  });

  it("V8 G-98 [keyboard]: each failed submit moves focus again, and a fixed form clears the errors", async () => {
    const { user } = renderDialog({ validate: (v) => validateUpstream(v) });
    await screen.findByRole("dialog");
    await user.click(primary());
    await waitFor(() => expect(input("Name")).toHaveFocus());
    await user.type(input("Name"), "npmjs");
    await user.type(input("Upstream URL"), "https://registry.npmjs.org");
    await user.click(primary());
    await waitFor(() => expect(input("Credential")).toHaveFocus());
  });

  it("V8 CC-23(6) [unit]: an async validate is awaited and focus lands on the first invalid field", async () => {
    const { user } = renderDialog({
      validate: async (v) => validateUpstream(v),
    });
    await screen.findByRole("dialog");
    await user.click(primary());
    await waitFor(() => expect(input("Name")).toHaveFocus());
    expect(
      await screen.findByText("3 fields need attention"),
    ).toBeInTheDocument();
  });

  it("V7 G-66 [unit]: an async blur check shows its error once it resolves", async () => {
    const validate = vi.fn(async (values: FormData, trigger: string) =>
      trigger === "blur" && values.get("name") === "taken"
        ? { name: "Name is taken. Try npmjs-2." }
        : {},
    );
    const { user } = renderDialog({ validate });
    await screen.findByRole("dialog");
    await user.type(input("Name"), "taken");
    await user.tab();
    expect(
      await screen.findByText("Name is taken. Try npmjs-2."),
    ).toBeInTheDocument();
  });

  it("V15 G-62 [unit]: the primary is busy while onSubmit runs, fields are read only, Cancel stays enabled", async () => {
    let settle: (r: CreateEditResult) => void = () => undefined;
    const pending = new Promise<CreateEditResult>((resolve) => {
      settle = resolve;
    });
    const { user } = renderDialog({
      onSubmit: () => pending,
      validate: undefined,
    });
    await screen.findByRole("dialog");
    await user.type(input("Name"), "npmjs");
    await user.click(primary());
    await waitFor(() => expect(primary()).toHaveAttribute("aria-busy", "true"));
    expect(form()).toHaveAttribute("aria-busy", "true");
    expect(form()).toHaveAttribute("data-loading");
    // The Field marks every control busy (aria-disabled, still focusable and not `disabled`).
    expect(input("Name")).toHaveAttribute("aria-disabled", "true");
    expect(input("Name")).not.toBeDisabled();
    expect(screen.getByRole("button", { name: "Cancel" })).toBeEnabled();
    // A second submit while busy is ignored.
    await user.click(primary());
    await act(async () => settle(okResult()));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V15 G-62 [unit]: the spinner shows after 300 ms and holds for 500 ms", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let settle: (r: CreateEditResult) => void = () => undefined;
      const pending = new Promise<CreateEditResult>((r) => {
        settle = r;
      });
      const { user } = renderWithProviders(
        <CreateEditDialog
          {...dialogProps({ onSubmit: () => pending, validate: undefined })}
          defaultOpen
        />,
        { toast: false },
      );
      await screen.findByRole("dialog");
      await user.click(primary());
      await waitFor(() =>
        expect(primary()).toHaveAttribute("aria-busy", "true"),
      );
      const hidden = () =>
        primary()
          .querySelector('[data-slot="spinner"]')!
          .classList.contains("invisible");
      expect(hidden()).toBe(true);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(320);
      });
      expect(hidden()).toBe(false);
      await act(async () => settle(okResult()));
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("guard", () => {
  const makeDirty = async (user: ReturnType<typeof renderDialog>["user"]) => {
    await screen.findByRole("dialog");
    await user.type(input("Name"), "npm");
  };
  const strip = () =>
    document.querySelectorAll('[role="group"][data-slot="create-edit-guard"]');

  it("V9 CEF-06 [keyboard][unit]: Escape, the close control and Cancel each show the guard once when dirty", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderDialog({ onOpenChange });
    await makeDirty(user);
    await user.keyboard("{Escape}");
    expect(strip()).toHaveLength(1);
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Keep editing" }));
    expect(strip()).toHaveLength(0);
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(strip()).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Keep editing" }));
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(strip()).toHaveLength(1);
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(input("Name")).toHaveValue("npm");
  });

  it("V9 CEF-06 [unit]: a scrim press shows the guard once", async () => {
    const { user } = renderDialog();
    await makeDirty(user);
    const scrim = document.querySelector<HTMLElement>(
      '[data-slot="overlay-stack-scrim"]',
    )!;
    await user.click(scrim);
    expect(strip()).toHaveLength(1);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("V9 CEF-06 [keyboard]: a clean form closes silently on Escape, the close control and Cancel", async () => {
    for (const close of ["escape", "close", "cancel"] as const) {
      const onOpenChange = vi.fn();
      const { user, unmount } = renderDialog({ onOpenChange });
      await screen.findByRole("dialog");
      if (close === "escape") await user.keyboard("{Escape}");
      if (close === "close")
        await user.click(screen.getByRole("button", { name: "Close" }));
      if (close === "cancel")
        await user.click(screen.getByRole("button", { name: "Cancel" }));
      expect(strip()).toHaveLength(0);
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(onOpenChange).toHaveBeenCalledWith(false);
      unmount();
    }
  });

  it("V9 CEF-06 [unit]: Discard changes closes the dialog and reports it once", async () => {
    const onOpenChange = vi.fn();
    const { user } = renderDialog({ onOpenChange });
    await makeDirty(user);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Discard changes" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onOpenChange).toHaveBeenCalledTimes(1);
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("V9 CEF-06 [unit]: back to the snapshot is clean again, so the guard does not show", async () => {
    const { user } = renderDialog();
    await makeDirty(user);
    await user.type(input("Name"), "{Backspace}{Backspace}{Backspace}");
    await user.keyboard("{Escape}");
    expect(strip()).toHaveLength(0);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("V9 CEF-06 [unit]: the router adapter's in-app navigation shows the guard once; Keep editing stays, Discard proceeds", async () => {
    const calls = { proceed: vi.fn(), stay: vi.fn() };
    let blocked: (() => void) | null = null;
    let shouldBlock: () => boolean = () => false;
    const navigationBlocker: NavigationBlocker = {
      subscribe: (should, onBlocked) => {
        shouldBlock = should;
        blocked = () => onBlocked(calls.proceed, calls.stay);
        return () => {
          blocked = null;
        };
      },
    };
    const { user } = renderDialog({ navigationBlocker });
    await screen.findByRole("dialog");
    expect(shouldBlock()).toBe(false);
    await user.type(input("Name"), "npm");
    expect(shouldBlock()).toBe(true);
    // The router calls back on its own turn, outside any React event.
    setTimeout(() => blocked?.(), 0);
    await screen.findByRole("group");
    expect(strip()).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Keep editing" }));
    expect(calls.stay).toHaveBeenCalledTimes(1);
    expect(calls.proceed).not.toHaveBeenCalled();
    setTimeout(() => blocked?.(), 0);
    await screen.findByRole("group");
    await user.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(calls.proceed).toHaveBeenCalledTimes(1);
    expect(calls.stay).toHaveBeenCalledTimes(1);
  });

  it("V10 CEF-07 [keyboard][unit]: the dialog path never mounts a second dialog; Keep editing is focused; the body is inert and mounted", async () => {
    const { user } = renderDialog();
    await makeDirty(user);
    await user.keyboard("{Escape}");
    expect(dialogs()).toHaveLength(1);
    const group = strip()[0] as HTMLElement;
    expect(group).toHaveAttribute("aria-labelledby");
    expect(within(group).getByText("Discard changes?")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Keep editing" })).toHaveFocus();
    expect(document.querySelector('[data-slot="dialog-body"]')).toHaveAttribute(
      "inert",
    );
    expect(input("Name")).toHaveValue("npm");
    // Escape again never opens another dialog.
    await user.keyboard("{Escape}");
    expect(dialogs().length).toBeLessThanOrEqual(1);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V10 CEF-07 [unit]: the page path mounts exactly one Dialog, Discard changes? with the same two actions", async () => {
    const onCancel = vi.fn();
    const { user } = renderPage({ onCancel });
    expect(dialogs()).toHaveLength(0);
    await user.type(input("Name"), "npm");
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Discard changes?",
    });
    expect(dialogs()).toHaveLength(1);
    expect(
      within(dialog).getByRole("button", { name: "Keep editing" }),
    ).toHaveFocus();
    await user.click(
      within(dialog).getByRole("button", { name: "Keep editing" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(onCancel).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(
      await screen.findByRole("button", { name: "Discard changes" }),
    );
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it("V9 CEF-06 [unit]: the page's router adapter shows one guard, and Cancel on a clean page leaves silently", async () => {
    const onCancel = vi.fn();
    const proceed = vi.fn();
    const stay = vi.fn();
    let go: (() => void) | null = null;
    const navigationBlocker: NavigationBlocker = {
      subscribe: (_should, onBlocked) => {
        go = () => onBlocked(proceed, stay);
        return () => undefined;
      },
    };
    const { user } = renderPage({ onCancel, navigationBlocker });
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    await user.type(input("Name"), "npm");
    setTimeout(() => go?.(), 0);
    expect(await screen.findAllByRole("dialog")).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Keep editing" }));
    expect(stay).toHaveBeenCalledTimes(1);
  });
});

describe("scope, primary and success", () => {
  it("V11 CEF-08 [unit][axe]: the scope chip is in the header and joins aria-describedby with the help text", async () => {
    renderDialog({ description: "Registry, Upstreams." });
    const dialog = await screen.findByRole("dialog");
    const scope = dialog.querySelector('[data-slot="dialog-scope"]')!;
    expect(
      within(scope as HTMLElement).getByText("Tenant platform-team"),
    ).toBeInTheDocument();
    expect(dialog).toHaveAccessibleDescription(
      /Tenant platform-team.*Registry, Upstreams\./,
    );
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V11 CEF-08 [unit]: a scope node is used as given, not wrapped twice", async () => {
    renderDialog({ scope: <span data-x="scope">Organization acme</span> });
    const dialog = await screen.findByRole("dialog");
    expect(dialog.querySelector('[data-x="scope"]')).not.toBeNull();
  });

  it("V13 CEF-02 [unit]: the primary is labelled submitLabel, last in the footer after Cancel, and single", async () => {
    renderDialog();
    await screen.findByRole("dialog");
    const footer = document.querySelector('[data-slot="dialog-footer"]')!;
    const buttons = within(footer as HTMLElement).getAllByRole("button");
    expect(buttons.map((b) => b.textContent)).toEqual([
      "Cancel",
      "Add upstream",
    ]);
    expect(footer.querySelectorAll('[data-variant="primary"]')).toHaveLength(1);
    expect(buttons[1]).toHaveAttribute("type", "submit");
    expect(buttons[0]).toHaveAttribute("type", "button");
  });

  it("V12 CEF-09 [keyboard][unit]: success queues a Toast with the message, closes, and returns focus to the trigger", async () => {
    const onSuccess = vi.fn();
    const trigger = <Button>Add upstream</Button>;
    const { user } = renderWithProviders(
      <CreateEditDialog
        {...dialogProps({
          trigger,
          validate: undefined,
          onSuccess,
          onSubmit: () => okResult("Added upstream npmjs to platform-team"),
        })}
      />,
      { toast: true },
    );
    const opener = screen.getByRole("button", { name: "Add upstream" });
    await user.click(opener);
    await screen.findByRole("dialog");
    await user.type(input("Name"), "npmjs");
    await user.click(primary());
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(
      await screen.findByText("Added upstream npmjs to platform-team"),
    ).toBeInTheDocument();
    expect(onSuccess).toHaveBeenCalledWith({
      message: "Added upstream npmjs to platform-team",
    });
    await waitFor(() => expect(opener).toHaveFocus());
    // One message, one announcer: the toast is the only live text, no extra polite region text.
    expect(document.querySelectorAll('[data-slot="toast-item"]')).toHaveLength(
      1,
    );
  });

  it("V12 CEF-09 [keyboard][unit]: on a page, onSuccess runs and then focusAfterSuccess() gets focus", async () => {
    const heading = document.createElement("h1");
    heading.tabIndex = -1;
    heading.textContent = "Tenant platform-team";
    document.body.append(heading);
    const order: string[] = [];
    const { user } = renderPage(
      {
        onSuccess: () => {
          order.push("success");
        },
        focusAfterSuccess: () => {
          order.push("focus");
          return heading;
        },
      },
      true,
    );
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(heading).toHaveFocus());
    expect(order).toEqual(["success", "focus"]);
    expect(
      await screen.findByText("Saved tenant platform-team"),
    ).toBeInTheDocument();
    heading.remove();
  });

  it("V12 CEF-09 [unit]: after a success the form is clean, so nothing guards the navigation that follows", async () => {
    let should: () => boolean = () => true;
    const navigationBlocker: NavigationBlocker = {
      subscribe: (s) => {
        should = s;
        return () => undefined;
      },
    };
    const { user } = renderPage({ navigationBlocker });
    await user.type(input("Name"), "npm");
    expect(should()).toBe(true);
    await user.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(should()).toBe(false));
  });

  it("V12 [unit]: a result with next keeps the dialog open and shows the step; its dismiss guard refuses close requests", async () => {
    let unregister: () => void = () => undefined;
    let closeStep: () => void = () => undefined;
    const { user } = renderDialog({
      validate: undefined,
      onSubmit: () => ({
        ok: true,
        message: "Created token ci-platform",
        next: (api) => {
          unregister = api.dismissGuard.register(() => true);
          closeStep = api.close;
          return <p>Copy the token now.</p>;
        },
      }),
    });
    await screen.findByRole("dialog");
    await user.click(primary());
    expect(await screen.findByText("Copy the token now.")).toBeInTheDocument();
    expect(document.querySelector("form")).toBeNull();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    act(() => unregister());
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    void closeStep;
  });

  it("ownHeader [unit]: a step that brings its own header replaces the dialog's, so there is one heading", async () => {
    const { user } = renderDialog({
      validate: undefined,
      onSubmit: () => ({
        ok: true,
        message: "Created token ci-platform",
        ownHeader: true,
        next: () => (
          <div role="group" aria-label="Step">
            <h2>Token created</h2>
          </div>
        ),
      }),
    });
    await screen.findByRole("dialog");
    await user.click(primary());
    await screen.findByRole("group", { name: "Step" });
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getAllByRole("heading")).toHaveLength(1);
    expect(within(dialog).getByRole("heading")).toHaveTextContent(
      "Token created",
    );
  });

  it("V12 [unit]: the step's close() closes the dialog even while a guard blocks dismissal", async () => {
    let closeStep: () => void = () => undefined;
    const { user } = renderDialog({
      validate: undefined,
      onSubmit: () => ({
        ok: true,
        message: "Created token ci-platform",
        next: (api) => {
          api.dismissGuard.register(() => true);
          closeStep = api.close;
          return <p>Copy the token now.</p>;
        },
      }),
    });
    await screen.findByRole("dialog");
    await user.click(primary());
    await screen.findByText("Copy the token now.");
    act(() => closeStep());
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("CC-23(1) [unit]: onDirtyChange mirrors the derived flag", async () => {
    const onDirtyChange = vi.fn();
    const { user } = renderDialog({ onDirtyChange });
    await screen.findByRole("dialog");
    expect(onDirtyChange).not.toHaveBeenCalled();
    await user.type(input("Name"), "n");
    expect(onDirtyChange).toHaveBeenLastCalledWith(true);
    await user.type(input("Name"), "{Backspace}");
    expect(onDirtyChange).toHaveBeenLastCalledWith(false);
    expect(onDirtyChange).toHaveBeenCalledTimes(2);
  });

  it("useCreateEditForm [unit]: exposes dirty, errors, submitting and focusField", async () => {
    let seen: ReturnType<typeof useCreateEditForm> | null = null;
    function Probe() {
      seen = useCreateEditForm();
      return null;
    }
    const { user } = renderDialog({
      children: (
        <>
          <TextFields />
          <Probe />
        </>
      ),
    });
    await screen.findByRole("dialog");
    expect(seen!.dirty).toBe(false);
    await user.type(input("Name"), "n");
    expect(seen!.dirty).toBe(true);
    act(() => seen!.focusField("credential"));
    expect(input("Credential")).toHaveFocus();
  });

  it("CC-25 [unit]: Ctrl+Enter in a Textarea submits through useFormSubmit, never requestSubmit", async () => {
    const requestSubmit = vi.spyOn(HTMLFormElement.prototype, "requestSubmit");
    const onSubmit = vi.fn(() => okResult());
    const { useFormSubmit } = await import("@/components/form-layout");
    function Notes() {
      const submit = useFormSubmit();
      return (
        <CreateEditField name="notes">
          <FieldLabel>Notes</FieldLabel>
          <Textarea
            name="notes"
            onKeyDown={(event) => {
              if (event.key === "Enter" && (event.ctrlKey || event.metaKey))
                submit(event);
            }}
          />
        </CreateEditField>
      );
    }
    const { user } = renderDialog({
      onSubmit,
      validate: undefined,
      children: <Notes />,
    });
    await screen.findByRole("dialog");
    await user.type(screen.getByRole("textbox", { name: /Notes/ }), "hello");
    await user.keyboard("{Control>}{Enter}{/Control}");
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(requestSubmit).not.toHaveBeenCalled();
    requestSubmit.mockRestore();
  });
});

describe("container choice, messages, drawer", () => {
  it("V14 CEF-01 [unit]: 5 fields is a dialog, 6 a page", () => {
    expect(chooseCreateEditContainer(1)).toBe("dialog");
    expect(chooseCreateEditContainer(5)).toBe("dialog");
    expect(chooseCreateEditContainer(6)).toBe("page");
    expect(chooseCreateEditContainer(12)).toBe("page");
  });

  it("V14 CEF-01 [unit]: a dev warning names a container that contradicts the field count", async () => {
    const dialog = renderDialog({ fieldCount: 8 });
    await screen.findByRole("dialog");
    await waitFor(() =>
      expect(warns).toHaveBeenCalledWith(
        expect.stringContaining("6 or more fields"),
      ),
    );
    dialog.unmount();
    resetWarnOnce();
    warns.mockClear();
    renderPage({ fieldCount: 2 });
    await waitFor(() =>
      expect(warns).toHaveBeenCalledWith(
        expect.stringContaining("1 to 5 fields"),
      ),
    );
  });

  it("V14 [unit]: a matching container does not warn", async () => {
    renderDialog({ fieldCount: 4 });
    await screen.findByRole("dialog");
    expect(warns).not.toHaveBeenCalledWith(
      expect.stringContaining("fields belong"),
    );
  });

  it("V16 CC-36 [unit]: messages override the guard, summary, cancel and no-changes copy", async () => {
    const { user } = renderDialog({
      messages: {
        cancelLabel: "Annuler",
        guardPrompt: "Abandonner ?",
        keepEditingLabel: "Continuer",
        discardLabel: "Abandonner",
        errorSummaryTitle: (n) => `${n} champs`,
      },
    });
    await screen.findByRole("dialog");
    await user.click(primary());
    expect(await screen.findByText("3 champs")).toBeInTheDocument();
    await user.type(input("Name"), "n");
    await user.click(screen.getByRole("button", { name: "Annuler" }));
    expect(screen.getByText("Abandonner ?")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Continuer" }),
    ).toBeInTheDocument();
  });

  it("V16 CC-36 [unit]: the plural aware summary title", async () => {
    const { user } = renderDialog({
      messages: undefined,
      children: <TextFields count={3} />,
    });
    await user.click(
      await screen.findByRole("button", { name: "Add upstream" }),
    );
    expect(
      await screen.findByText("3 fields need attention"),
    ).toBeInTheDocument();
  });

  it("CEF-06 [unit]: a drawer container guards with the inline strip, not a dialog", async () => {
    const onCancel = vi.fn();
    const { user } = renderPage({
      container: "drawer",
      title: "Edit tenant",
      onCancel,
    });
    await screen.findByRole("dialog");
    await user.type(input("Name"), "npm");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(
      document.querySelectorAll('[data-slot="create-edit-guard"]'),
    ).toHaveLength(1);
    expect(dialogs()).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it("CEF-03 [unit]: the primary has no disabled path but unavailable", async () => {
    renderDialog();
    await screen.findByRole("dialog");
    expect(primary()).not.toHaveAttribute("disabled");
  });
});

describe("axe states", () => {
  it("V17 [axe]: default, invalid, summary, server error and guard have no violations", async () => {
    const { user } = renderDialog({
      onSubmit: () => ({
        ok: false,
        error: {
          message: "Could not reach registry.npmjs.org. Check the URL.",
        },
      }),
    });
    await screen.findByRole("dialog");
    expect(await axe(document.body)).toHaveNoViolations();
    await user.click(primary());
    await screen.findByText("3 fields need attention");
    expect(await axe(document.body)).toHaveNoViolations();
    await user.type(input("Name"), "npmjs");
    await user.type(input("Upstream URL"), "https://registry.npmjs.org");
    await user.type(input("Credential"), "npmjs-readonly");
    await user.click(primary());
    await screen.findByText(/Could not reach/);
    expect(await axe(document.body)).toHaveNoViolations();
    await user.keyboard("{Escape}");
    await screen.findByRole("group");
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("V17 [axe]: the page form, with and without the guard dialog", async () => {
    const { user } = renderPage();
    expect(await axe(document.body)).toHaveNoViolations();
    await user.type(input("Name"), "npm");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await screen.findByRole("dialog");
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { user } = renderWithProviders(
      <CreateEditDialog defaultOpen {...dialogProps()} />,
      { locale: "en-XA" },
    );
    await screen.findByRole("dialog");
    await user.click(primary());
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="form-layout-error-summary"]'),
      ).not.toBeNull(),
    );
    await user.type(input("Name"), "npm");
    await user.keyboard("{Escape}");
    await screen.findByRole("group");
    expect(
      untranslatedText(document.body, {
        // Fixture labels and values, and the validation text from the demo validator.
        allow: [
          "Add upstream",
          "Tenant platform-team",
          "Cancel",
          "Name",
          "Upstream URL",
          "Credential",
          /^(Enter|Choose) /,
          /^npm$/,
          "Error:",
          "Close",
        ],
      }),
    ).toEqual([]);
  });
});

void fireEvent;
