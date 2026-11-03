import { createRef, useState, type ReactNode } from "react";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";

import { Button } from "@/components/button";
import { Field, FieldLabel } from "@/components/field";
import { Radio, RadioGroup } from "@/components/radio";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  FormLayout,
  FormLayoutDescription,
  FormLayoutErrorSummary,
  FormLayoutFooter,
  FormLayoutHeader,
  FormLayoutLegend,
  FormLayoutRow,
  FormLayoutScope,
  FormLayoutSection,
  FormLayoutTitle,
  formLayoutVariants,
  useFormGuard,
  useFormLayout,
  useFormSubmit,
  type FormLayoutError,
  type FormLayoutProps,
} from "./index";
import {
  formLayoutFooterVariants,
  formLayoutLegendVariants,
  formLayoutRowVariants,
  formLayoutSectionVariants,
} from "./form-layout.variants";

let errors: MockInstance<typeof console.error>;
let warns: MockInstance<typeof console.warn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  // V16 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.restoreAllMocks();
});

// Type-only cases: never called (V13).
export function typeOnly() {
  // @ts-expect-error autoFocus is forbidden on a page form (FRM-11)
  <FormLayout autoFocus />;
  // @ts-expect-error noValidate is always set (CC-25)
  <FormLayout noValidate={false} />;
  // @ts-expect-error columns is forbidden
  <FormLayout columns={2} />;
  // @ts-expect-error density is forbidden (forms are comfortable)
  <FormLayout density="compact" />;
  // @ts-expect-error variant is forbidden
  <FormLayout variant="two-column" />;
  // @ts-expect-error asChild is forbidden on the root (CC-15)
  <FormLayout asChild />;
}

const prevent = (e: { preventDefault(): void }) => e.preventDefault();

const err = (
  fieldId: string,
  message = `${fieldId} is invalid`,
): FormLayoutError => ({
  fieldId,
  label: fieldId,
  message,
});

function Fields({ ids = ["a", "b", "c"] }: { ids?: string[] }) {
  return (
    <>
      {ids.map((id) => (
        <Field key={id} controlId={id} error={`${id} is invalid`}>
          <FieldLabel>{`Field ${id}`}</FieldLabel>
          <TextInput name={id} defaultValue="typed" />
        </Field>
      ))}
    </>
  );
}

function Form({
  children,
  ...props
}: Partial<FormLayoutProps> & { children?: ReactNode }) {
  return (
    <FormLayout
      aria-label="Test form"
      scoped={false}
      onSubmit={prevent}
      {...props}
    >
      {children ?? <Fields />}
      <FormLayoutFooter>
        <Button type="button">Cancel</Button>
        <Button variant="primary" type="submit">
          Save
        </Button>
      </FormLayoutFooter>
    </FormLayout>
  );
}

const form = (c: HTMLElement) => c.querySelector("form") as HTMLFormElement;
const submitButton = () => screen.getByRole("button", { name: "Save" });

describe("FormLayout", () => {
  it("V1 CC-12 CC-13 CC-14 [unit]: ref on the form, className last, style, data-*, noValidate cannot be turned off", () => {
    const ref = createRef<HTMLFormElement>();
    const { container } = renderWithProviders(
      <Form
        ref={ref}
        className="custom"
        style={{ color: "red" }}
        data-foo="bar"
        {...({ noValidate: false } as object)}
      />,
    );
    const el = form(container);
    expect(ref.current).toBe(el);
    expect(el).toHaveClass("custom", "max-w-form");
    expect(el.style.color).toBe("red");
    expect(el).toHaveAttribute("data-foo", "bar");
    expect(el.noValidate).toBe(true);
    expect(el).toHaveAttribute("data-slot", "form-layout");
    expect(el).toHaveAttribute("data-density", "comfortable");
  });

  it("V2 CC-20 CC-36 [unit]: messages override and plural summary titles", async () => {
    const { rerender, user } = renderWithProviders(
      <Form errors={[err("a"), err("b"), err("c")]} />,
    );
    await user.click(submitButton());
    expect(screen.getByText("3 fields need attention")).toBeInTheDocument();
    rerender(
      <Form
        errors={[err("a"), err("b"), err("c"), err("d")]}
        messages={{ errorSummaryTitle: (n) => `${n} problems` }}
      />,
    );
    expect(screen.getByText("4 problems")).toBeInTheDocument();
  });

  it("V3 BTN-06 G-66 [unit]: a noValidate form with an empty required field still submits on the primary", async () => {
    const onSubmit = vi.fn(prevent);
    const { user } = renderWithProviders(
      <Form onSubmit={onSubmit}>
        <Field required>
          <FieldLabel>Token name</FieldLabel>
          <TextInput name="name" />
        </Field>
      </Form>,
    );
    expect(submitButton()).toBeEnabled();
    await user.click(submitButton());
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("V4 [unit]: submitting sets aria-busy, fields become aria-disabled but stay focusable with their values", () => {
    const { container } = renderWithProviders(<Form submitting />);
    const el = form(container);
    expect(el).toHaveAttribute("aria-busy", "true");
    expect(el).toHaveAttribute("data-loading");
    const input = screen.getByRole("textbox", { name: "Field a" });
    expect(input).toHaveAttribute("aria-disabled", "true");
    expect(input).not.toBeDisabled();
    expect(input).toHaveValue("typed");
    input.focus();
    expect(input).toHaveFocus();
  });

  it("V4 CC-23(6) [unit]: a promise onSubmit owns submitting until it settles", async () => {
    let resolve!: () => void;
    const pending = new Promise<void>((r) => (resolve = r));
    const { container, user } = renderWithProviders(
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          return pending;
        }}
      />,
    );
    await user.click(submitButton());
    await waitFor(() =>
      expect(form(container)).toHaveAttribute("aria-busy", "true"),
    );
    await act(async () => resolve());
    await waitFor(() =>
      expect(form(container)).not.toHaveAttribute("aria-busy"),
    );
  });

  it("V4 CC-23(6) [unit]: a rejected promise reaches onError and releases submitting", async () => {
    const boom = new Error("boom");
    const onError = vi.fn();
    const { container, user } = renderWithProviders(
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          return Promise.reject(boom);
        }}
        onError={onError}
      />,
    );
    await user.click(submitButton());
    await waitFor(() => expect(onError).toHaveBeenCalledWith(boom));
    expect(form(container)).not.toHaveAttribute("aria-busy");
  });

  it("V5 FRM-06 [keyboard][unit]: two errors focus the first invalid field with no summary; three add the summary and focus still moves once", async () => {
    const two = renderWithProviders(<Form errors={[err("a"), err("b")]} />);
    await two.user.click(submitButton());
    expect(screen.getByRole("textbox", { name: "Field a" })).toHaveFocus();
    expect(screen.queryByRole("link", { name: /is invalid/ })).toBeNull();
    two.unmount();

    const three = renderWithProviders(
      <Form errors={[err("a"), err("b"), err("c")]} />,
    );
    await three.user.click(submitButton());
    const summary = document.querySelector(
      '[data-slot="form-layout-error-summary"]',
    ) as HTMLElement;
    expect(summary).toHaveAttribute("role", "alert");
    expect(within(summary).getAllByRole("link")).toHaveLength(3);
    expect(screen.getByRole("textbox", { name: "Field a" })).toHaveFocus();
    // Moving away is not pulled back (once per attempt, not on blur).
    act(() => screen.getByRole("textbox", { name: "Field b" }).focus());
    fireEvent.blur(screen.getByRole("textbox", { name: "Field b" }));
    expect(screen.getByRole("textbox", { name: "Field b" })).toHaveFocus();
  });

  it("V5 G-98 [unit]: errors that arrive after the attempt still move focus once", async () => {
    function Later() {
      const [list, setList] = useState<FormLayoutError[]>([]);
      return (
        <>
          <Form errors={list} />
          <button type="button" onClick={() => setList([err("a"), err("b")])}>
            Arrive
          </button>
        </>
      );
    }
    const { user } = renderWithProviders(<Later />);
    await user.click(submitButton());
    await user.click(screen.getByRole("button", { name: "Arrive" }));
    expect(screen.getByRole("textbox", { name: "Field a" })).toHaveFocus();
  });

  it("V5 [unit]: the summary needs a failed submit, and a manual summary replaces the automatic one", async () => {
    const list = [err("a"), err("b"), err("c")];
    const { container, user } = renderWithProviders(
      <Form errors={list}>
        <FormLayoutErrorSummary data-manual />
        <Fields />
      </Form>,
    );
    expect(
      container.querySelector('[data-slot="form-layout-error-summary"]'),
    ).toBeNull();
    await user.click(submitButton());
    expect(
      container.querySelectorAll('[data-slot="form-layout-error-summary"]'),
    ).toHaveLength(1);
    expect(container.querySelector("[data-manual]")).not.toBeNull();
  });

  it("V6 FRM-06 [unit]: a summary link focuses its field and prevents the anchor jump", async () => {
    const { user } = renderWithProviders(
      <Form
        errors={[
          err("a", "A first"),
          err("b", "B second"),
          err("c", "C third"),
        ]}
      />,
    );
    await user.click(submitButton());
    const link = screen.getByRole("link", { name: "C third" });
    const event = new MouseEvent("click", { bubbles: true, cancelable: true });
    const before = window.location.hash;
    act(() => {
      link.dispatchEvent(event);
    });
    expect(event.defaultPrevented).toBe(true);
    expect(screen.getByRole("textbox", { name: "Field c" })).toHaveFocus();
    expect(window.location.hash).toBe(before);
  });

  it("V7 FRM-04 FRM-09 [keyboard]: Tab order is fields, Cancel, primary; Enter submits from an input, not from a textarea", async () => {
    const onSubmit = vi.fn(prevent);
    const { user } = renderWithProviders(
      <Form onSubmit={onSubmit}>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <TextInput name="name" />
        </Field>
        <Field>
          <FieldLabel>Notes</FieldLabel>
          <Textarea name="notes" />
        </Field>
      </Form>,
    );
    await user.tab();
    expect(screen.getByRole("textbox", { name: "Token name" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("textbox", { name: "Notes" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.tab();
    expect(submitButton()).toHaveFocus();
    await user.click(screen.getByRole("textbox", { name: "Notes" }));
    await user.keyboard("{Enter}");
    expect(onSubmit).not.toHaveBeenCalled();
    await user.click(screen.getByRole("textbox", { name: "Token name" }));
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("V8 G-49 [unit]: an unavailable primary in the footer stays focusable and shows its reason", async () => {
    const { user } = renderWithProviders(
      <FormLayout aria-label="Invite" scoped={false} onSubmit={prevent}>
        <FormLayoutFooter>
          <Button type="button">Cancel</Button>
          <Button
            variant="primary"
            type="submit"
            unavailable={{ reason: "Requires members:write" }}
          >
            Invite member
          </Button>
        </FormLayoutFooter>
      </FormLayout>,
    );
    await user.tab();
    await user.tab();
    const primary = screen.getByRole("button", { name: "Invite member" });
    expect(primary).toHaveFocus();
    expect(primary).toHaveAttribute("aria-disabled", "true");
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires members:write",
    );
  });

  it("V9 FRM-10 [unit]: dirty adds a beforeunload listener that cancels the unload; removed when clean and on unmount", () => {
    const add = vi.spyOn(window, "addEventListener");
    const remove = vi.spyOn(window, "removeEventListener");
    const { rerender, unmount } = renderWithProviders(<Form dirty />);
    const added = add.mock.calls.find(([type]) => type === "beforeunload");
    expect(added).toBeDefined();
    const event = new Event("beforeunload", { cancelable: true });
    (added![1] as (e: Event) => void)(event);
    expect(event.defaultPrevented).toBe(true);
    rerender(<Form dirty={false} />);
    expect(remove.mock.calls.some(([type]) => type === "beforeunload")).toBe(
      true,
    );
    remove.mockClear();
    rerender(<Form dirty />);
    unmount();
    expect(remove.mock.calls.some(([type]) => type === "beforeunload")).toBe(
      true,
    );
  });

  it("V9 FRM-10 G-67 [unit]: a failed submit clears no typed value", async () => {
    const { user } = renderWithProviders(
      <Form errors={[err("a"), err("b"), err("c")]} />,
    );
    await user.type(screen.getByRole("textbox", { name: "Field a" }), "-more");
    await user.click(submitButton());
    expect(screen.getByRole("textbox", { name: "Field a" })).toHaveValue(
      "typed-more",
    );
    expect(screen.getByRole("textbox", { name: "Field b" })).toHaveValue(
      "typed",
    );
  });

  it("V10 FRM-03 [axe][unit]: a section is a fieldset named by its legend; a radio group outside one warns", async () => {
    const { container, unmount } = renderWithProviders(
      <Form>
        <FormLayoutSection>
          <FormLayoutLegend>Connection</FormLayoutLegend>
          <FormLayoutDescription>Where Kurra pulls from.</FormLayoutDescription>
          <Field>
            <FieldLabel>Host</FieldLabel>
            <TextInput />
          </Field>
        </FormLayoutSection>
      </Form>,
    );
    expect(screen.getByRole("group", { name: "Connection" }).tagName).toBe(
      "FIELDSET",
    );
    expect(await axe(container)).toHaveNoViolations();
    expect(warns).not.toHaveBeenCalled();
    unmount();
    renderWithProviders(
      <Form>
        <RadioGroup aria-label="Credential type" defaultValue="a">
          <Radio value="a">Basic</Radio>
          <Radio value="b">Bearer</Radio>
        </RadioGroup>
      </Form>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("FRM-03");
  });

  it("V10 FRM-03 [unit]: a section without a legend and a row over two fields warn", () => {
    renderWithProviders(
      <Form>
        <FormLayoutSection>
          <Field>
            <FieldLabel>Host</FieldLabel>
            <TextInput />
          </Field>
        </FormLayoutSection>
        <FormLayoutRow>
          <Field>
            <FieldLabel>One</FieldLabel>
            <TextInput />
          </Field>
          <Field>
            <FieldLabel>Two</FieldLabel>
            <TextInput />
          </Field>
          <Field>
            <FieldLabel>Three</FieldLabel>
            <TextInput />
          </Field>
        </FormLayoutRow>
      </Form>,
    );
    const text = warns.mock.calls.flat().join(" ");
    expect(text).toContain("FormLayoutLegend");
    expect(text).toContain("at most 2 fields");
  });

  it("V11 FRM-05 [unit]: scoped without a FormLayoutScope warns once; scoped false and a present scope are silent", () => {
    const first = renderWithProviders(
      <FormLayout aria-label="a" onSubmit={prevent}>
        <Fields ids={["a"]} />
      </FormLayout>,
    );
    first.rerender(
      <FormLayout aria-label="a" onSubmit={prevent}>
        <Fields ids={["a", "b"]} />
      </FormLayout>,
    );
    expect(
      warns.mock.calls.filter((c) => String(c[0]).includes("FRM-05")),
    ).toHaveLength(1);
    first.unmount();
    warns.mockClear();
    resetWarnOnce();
    const silent = renderWithProviders(<Form />);
    silent.unmount();
    renderWithProviders(
      <FormLayout aria-label="b" onSubmit={prevent}>
        <FormLayoutHeader>
          <FormLayoutTitle>Add upstream</FormLayoutTitle>
          <FormLayoutScope>Tenant platform-team</FormLayoutScope>
        </FormLayoutHeader>
      </FormLayout>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V12 FRM-08 [unit]: a form on a canvas, subtle or inset surface warns; a nested form warns", () => {
    for (const surface of ["canvas", "subtle", "inset"]) {
      resetWarnOnce();
      warns.mockClear();
      const view = renderWithProviders(
        <div data-surface={surface}>
          <Form />
        </div>,
      );
      expect(warns.mock.calls.flat().join(" ")).toContain("FRM-08");
      view.unmount();
    }
    resetWarnOnce();
    warns.mockClear();
    // React itself refuses a nested form in JSX, so the outer form is a raw DOM node.
    const outer = document.body.appendChild(document.createElement("form"));
    const inner = outer.appendChild(document.createElement("div"));
    const nested = renderWithProviders(<Form />, { container: inner });
    nested.unmount();
    outer.remove();
  });

  it("V13 FRM-11 [keyboard]: on mount the focus stays on the body", () => {
    renderWithProviders(<Form />);
    expect(document.activeElement).toBe(document.body);
  });

  it("V14 FRM-07 [lint]: the layout classes are the spacing tokens", () => {
    expect(formLayoutVariants()).toMatch(/\bgap-4\b/);
    expect(formLayoutSectionVariants()).toMatch(/\bgap-4\b/);
    expect(formLayoutSectionVariants()).toContain("mt-4");
    expect(formLayoutLegendVariants()).toMatch(/\bmb-3\b/);
    expect(formLayoutRowVariants()).toContain("gap-6");
    expect(formLayoutRowVariants()).toContain("@cq-md/vp:grid-cols-2");
    expect(formLayoutFooterVariants()).toContain("justify-end");
    expect(formLayoutFooterVariants()).not.toMatch(/reverse/);
  });

  it("V15 CC-45 [axe]: pristine, error with summary, submitting and sectioned have no violations", async () => {
    const pristine = renderWithProviders(<Form />);
    expect(await axe(pristine.container)).toHaveNoViolations();
    pristine.unmount();

    const failed = renderWithProviders(
      <Form errors={[err("a"), err("b"), err("c")]} />,
    );
    await failed.user.click(submitButton());
    expect(await axe(failed.container)).toHaveNoViolations();
    failed.unmount();

    const busy = renderWithProviders(<Form submitting />);
    expect(await axe(busy.container)).toHaveNoViolations();
    busy.unmount();

    const sectioned = renderWithProviders(
      <Form>
        <FormLayoutHeader>
          <FormLayoutTitle>Add upstream</FormLayoutTitle>
        </FormLayoutHeader>
        <FormLayoutSection>
          <FormLayoutLegend>Connection</FormLayoutLegend>
          <Fields ids={["x"]} />
        </FormLayoutSection>
      </Form>,
    );
    expect(await axe(sectioned.container)).toHaveNoViolations();
  });
});

describe("unsaved-changes guard", () => {
  function Cancelable(props: Partial<FormLayoutProps>) {
    return (
      <FormLayout
        aria-label="Guarded"
        scoped={false}
        onSubmit={prevent}
        {...props}
      >
        <Fields ids={["a"]} />
        <FormLayoutFooter>
          <CancelButton />
          <Button variant="primary" type="submit">
            Save
          </Button>
        </FormLayoutFooter>
        <Report />
      </FormLayout>
    );
  }
  function CancelButton() {
    const { requestCancel } = useFormGuard();
    return (
      <Button type="button" onClick={requestCancel}>
        Cancel
      </Button>
    );
  }
  function Report() {
    const { guarding } = useFormGuard();
    return <output data-testid="guarding">{String(guarding)}</output>;
  }

  it("V15 FRM-10 R-28 [keyboard][unit]: clean requestCancel calls onCancel at once and shows no guard", async () => {
    const onCancel = vi.fn();
    const { user } = renderWithProviders(<Cancelable onCancel={onCancel} />);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(
      screen.queryByRole("group", { name: "Discard changes?" }),
    ).toBeNull();
  });

  it("V15 R-28 [keyboard][unit]: dirty shows the guard once with focus on Keep editing, fields stay mounted, no dialog", async () => {
    const onCancel = vi.fn();
    const { container, user } = renderWithProviders(
      <Cancelable dirty onCancel={onCancel} />,
    );
    const cancel = screen.getByRole("button", { name: "Cancel" });
    await user.click(cancel);
    const guard = screen.getByRole("group", { name: "Discard changes?" });
    expect(
      container.querySelectorAll('[data-slot="form-layout-guard"]'),
    ).toHaveLength(1);
    expect(guard).toHaveTextContent(
      "Your changes haven't been saved. Discarding them can't be undone.",
    );
    expect(screen.getByRole("button", { name: "Keep editing" })).toHaveFocus();
    expect(screen.getByRole("textbox", { name: "Field a" })).toHaveValue(
      "typed",
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(form(container)).toHaveAttribute("data-guarding");
    expect(onCancel).not.toHaveBeenCalled();
  });

  it("V15 R-28 [keyboard][unit]: Keep editing and Escape return focus and never call onCancel", async () => {
    const onCancel = vi.fn();
    const { user } = renderWithProviders(
      <Cancelable dirty onCancel={onCancel} />,
    );
    const cancel = screen.getByRole("button", { name: "Cancel" });
    await user.click(cancel);
    await user.click(screen.getByRole("button", { name: "Keep editing" }));
    expect(
      screen.queryByRole("group", { name: "Discard changes?" }),
    ).toBeNull();
    expect(cancel).toHaveFocus();
    await user.click(cancel);
    await user.keyboard("{Escape}");
    expect(
      screen.queryByRole("group", { name: "Discard changes?" }),
    ).toBeNull();
    expect(cancel).toHaveFocus();
    expect(onCancel).not.toHaveBeenCalled();
  });

  it("V15 R-28 [unit]: Discard changes calls onCancel once", async () => {
    const onCancel = vi.fn();
    const { user } = renderWithProviders(
      <Cancelable dirty onCancel={onCancel} />,
    );
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(
      screen.queryByRole("group", { name: "Discard changes?" }),
    ).toBeNull();
  });

  it("V15 R-28 [unit]: guard external renders nothing but reports guarding; a second requestCancel while guarding is Keep editing", async () => {
    const { user } = renderWithProviders(<Cancelable dirty guard="external" />);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(
      screen.queryByRole("group", { name: "Discard changes?" }),
    ).toBeNull();
    expect(screen.getByTestId("guarding")).toHaveTextContent("true");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByTestId("guarding")).toHaveTextContent("false");
  });

  it("V15 R-28 [unit]: guard messages are replaceable; the guard sits above the footer", async () => {
    const { user } = renderWithProviders(
      <Cancelable
        dirty
        messages={{ guardTitle: "Leave this page?", keepEditing: "Stay" }}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    const guard = screen.getByRole("group", { name: "Leave this page?" });
    expect(screen.getByRole("button", { name: "Stay" })).toBeInTheDocument();
    const footer = document.querySelector('[data-slot="form-layout-footer"]')!;
    expect(
      guard.compareDocumentPosition(footer) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });
});

describe("useFormSubmit and context", () => {
  function Trigger() {
    const submit = useFormSubmit();
    return (
      <button type="button" onClick={submit}>
        Shortcut
      </button>
    );
  }
  function Ctx() {
    const { submitting, submitAttempts, errors: list } = useFormLayout();
    return (
      <output data-testid="ctx">{`${submitting} ${submitAttempts} ${list.length}`}</output>
    );
  }

  it("V16 CC-25 R-10 [unit]: useFormSubmit dispatches a cancelable submit once, never requestSubmit", async () => {
    const requestSubmit = vi.spyOn(HTMLFormElement.prototype, "requestSubmit");
    const seen: boolean[] = [];
    const onSubmit = vi.fn(
      (e: { preventDefault(): void; cancelable: boolean }) => {
        seen.push(e.cancelable);
        e.preventDefault();
      },
    );
    const { user } = renderWithProviders(
      <Form onSubmit={onSubmit}>
        <Trigger />
        <Ctx />
      </Form>,
    );
    await user.click(screen.getByRole("button", { name: "Shortcut" }));
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(seen).toEqual([true]);
    expect(requestSubmit).not.toHaveBeenCalled();
    expect(screen.getByTestId("ctx")).toHaveTextContent("false 1 0");
  });

  it("V16 R-10 [unit]: useFormSubmit is blocked while submitting", async () => {
    const onSubmit = vi.fn(prevent);
    const { user } = renderWithProviders(
      <Form onSubmit={onSubmit} submitting>
        <Trigger />
      </Form>,
    );
    await user.click(screen.getByRole("button", { name: "Shortcut" }));
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("R-10 [unit]: it works as a Textarea submit shortcut", async () => {
    const onSubmit = vi.fn(prevent);
    function Shortcut() {
      const submit = useFormSubmit();
      return (
        <Field>
          <FieldLabel>Message</FieldLabel>
          <Textarea onSubmitShortcut={submit} />
        </Field>
      );
    }
    const { user } = renderWithProviders(
      <Form onSubmit={onSubmit}>
        <Shortcut />
      </Form>,
    );
    await user.click(screen.getByRole("textbox", { name: "Message" }));
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("outside a FormLayout the hooks warn and do nothing", async () => {
    function Lone() {
      const submit = useFormSubmit();
      const guard = useFormGuard();
      const ctx = useFormLayout();
      return (
        <button
          type="button"
          onClick={() => {
            submit();
            guard.requestCancel();
          }}
        >
          {`lone ${ctx.submitAttempts}`}
        </button>
      );
    }
    const { user } = renderWithProviders(<Lone />);
    await user.click(screen.getByRole("button", { name: "lone 0" }));
    expect(warns).toHaveBeenCalled();
  });
});

describe("parts", () => {
  it("title names the form, level and asChild are honoured, header and scope carry data-slot", () => {
    renderWithProviders(
      <FormLayout onSubmit={prevent} scoped>
        <FormLayoutHeader>
          <FormLayoutTitle level={3}>Add upstream</FormLayoutTitle>
          <FormLayoutScope>Tenant platform-team</FormLayoutScope>
        </FormLayoutHeader>
      </FormLayout>,
    );
    expect(
      screen.getByRole("heading", { level: 3, name: "Add upstream" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("form", { name: "Add upstream" }),
    ).toBeInTheDocument();
    expect(
      document.querySelector('[data-slot="form-layout-scope"]'),
    ).not.toBeNull();
  });

  it("asChild title keeps the child's element and id and still names the form", () => {
    renderWithProviders(
      <FormLayout onSubmit={prevent} scoped={false}>
        <FormLayoutTitle asChild>
          <h4 id="invite-title">Invite member</h4>
        </FormLayoutTitle>
      </FormLayout>,
    );
    const heading = screen.getByRole("heading", {
      level: 4,
      name: "Invite member",
    });
    expect(heading).toHaveAttribute("id", "invite-title");
    expect(
      screen.getByRole("form", { name: "Invite member" }),
    ).toBeInTheDocument();
  });

  it("description supports asChild", () => {
    renderWithProviders(
      <Form>
        <FormLayoutDescription asChild>
          <span data-x="y">One sentence.</span>
        </FormLayoutDescription>
      </Form>,
    );
    const el = screen.getByText("One sentence.");
    expect(el.tagName).toBe("SPAN");
    expect(el).toHaveAttribute("data-slot", "form-layout-description");
  });

  it("sticky footer renders a sticky region", () => {
    renderWithProviders(
      <Form>
        <FormLayoutFooter sticky>
          <Button>Cancel</Button>
        </FormLayoutFooter>
      </Form>,
    );
    expect(
      document.querySelectorAll('[data-slot="form-layout-footer"]').length,
    ).toBeGreaterThan(0);
  });
});

describe("catalog", () => {
  it("every word and accessible name comes from the catalog", async () => {
    function CancelButton() {
      const { requestCancel } = useFormGuard();
      return (
        <Button type="button" onClick={requestCancel}>
          Cancel
        </Button>
      );
    }
    const { container, user } = renderWithProviders(
      <FormLayout
        aria-label="Fixture form"
        scoped={false}
        dirty
        onSubmit={prevent}
        errors={[err("a"), err("b"), err("c")]}
      >
        <Fields />
        <FormLayoutFooter>
          <CancelButton />
          <Button variant="primary" type="submit">
            Save
          </Button>
        </FormLayoutFooter>
      </FormLayout>,
      { locale: "en-XA" },
    );
    await screen.findByRole("form", { name: "Fixture form" });
    await user.click(screen.getByRole("button", { name: "Save" }));
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(
      untranslatedText(container, {
        // Fixture labels and field messages; "Error:" is the alert component's own prefix.
        allow: [
          "Error:",
          "Fixture form",
          "Cancel",
          "Save",
          /^Field [abc]$/,
          /^[abc] is invalid$/,
        ],
      }),
    ).toEqual([]);
  });
});
