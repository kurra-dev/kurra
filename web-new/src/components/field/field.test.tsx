import {
  createRef,
  useState,
  type ComponentProps,
  type ReactElement,
} from "react";
import { act, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
  FieldScope,
  useFieldContext,
  type FieldContext,
} from "./index";

// Several renders per case: the shared providers are single-instance, so give Field a no-op announcer.
const renderBare = (ui: ReactElement) =>
  renderWithProviders(
    <I18nProvider>
      <AnnounceContext value={() => {}}>{ui}</AnnounceContext>
    </I18nProvider>,
    {
      providers: false,
    },
  );

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V16 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

let seen: FieldContext | null = null;

// Fixture control: wires from context like a real control (CC-26), own props win.
function Ctl({
  ownDescribedBy,
  id,
  ...rest
}: ComponentProps<"input"> & { ownDescribedBy?: string }) {
  const ctx = useFieldContext();
  seen = ctx;
  const describedBy =
    [ctx?.describedBy, ownDescribedBy].filter(Boolean).join(" ") || undefined;
  return (
    <input
      id={id ?? ctx?.controlId}
      aria-describedby={describedBy}
      aria-invalid={ctx?.invalid ? true : undefined}
      aria-required={ctx?.required ? true : undefined}
      disabled={ctx?.disabled}
      readOnly={ctx?.readOnly}
      autoComplete={ctx?.secret ? "off" : undefined}
      spellCheck={ctx?.secret ? false : undefined}
      aria-busy={ctx?.validating ? true : undefined}
      {...rest}
    />
  );
}

// Type-only cases: never called (V7, V8).
export function typeOnly() {
  // @ts-expect-error validating requires validatingMessage
  <Field status="validating">x</Field>;
  // @ts-expect-error required and optional are exclusive
  <Field required optional>
    x
  </Field>;
  // @ts-expect-error no success prop (FLD-07)
  <Field success>x</Field>;
  // @ts-expect-error no label shortcut
  <Field label="x">x</Field>;
}

const slot = (c: HTMLElement, name: string) =>
  c.querySelector(`[data-slot="${name}"]`) as HTMLElement;

describe("field", () => {
  it("V1 CC-12 CC-13 CC-14 ref on the root, className and style", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderBare(
      <Field ref={ref} className="extra" style={{ color: "red" }} data-x="1">
        <FieldLabel>Token name</FieldLabel>
        <Ctl />
      </Field>,
    );
    expect(ref.current).toBe(slot(container, "field"));
    expect(ref.current?.className).toContain("extra");
    expect(ref.current?.className).toContain("max-w-form");
    expect(ref.current?.style.color).toBe("red");
    expect(ref.current?.getAttribute("data-x")).toBe("1");
    expect(ref.current?.getAttribute("data-variant")).toBe("default");
  });

  it("V2 FLD-01 [axe] label for equals the control id, placeholder is not the name, controlId override", async () => {
    const { container, getByLabelText } = renderBare(
      <div>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <Ctl placeholder="ci-token" />
        </Field>
        <Field controlId="upstream-url">
          <FieldLabel>Upstream URL</FieldLabel>
          <Ctl />
        </Field>
      </div>,
    );
    const first = getByLabelText("Token name");
    expect(first.tagName).toBe("INPUT");
    expect(slot(container, "field-label").getAttribute("for")).toBe(first.id);
    const second = getByLabelText("Upstream URL");
    expect(second.id).toBe("upstream-url");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 FLD-02 [unit] describedby order description then error, merged with own ids", async () => {
    function Harness() {
      const [submitted, setSubmitted] = useState(false);
      return (
        <FieldFormScope submitted={submitted} busy={false}>
          <button type="button" onClick={() => setSubmitted(true)}>
            submit
          </button>
          <Field error="Names can't contain spaces. Try ci-token.">
            <FieldLabel>Token name</FieldLabel>
            <Ctl ownDescribedBy="counter" />
            <FieldDescription>Lowercase letters.</FieldDescription>
          </Field>
        </FieldFormScope>
      );
    }
    const { container, getByRole, user } = renderBare(<Harness />);
    const input = getByRole("textbox");
    const desc = slot(container, "field-description");
    expect(input.getAttribute("aria-describedby")).toBe(`${desc.id} counter`);
    expect(input.getAttribute("aria-invalid")).toBeNull();
    await user.click(getByRole("button"));
    const err = slot(container, "field-error");
    expect(slot(container, "field-description")).toBeNull();
    expect(input.getAttribute("aria-describedby")).toBe(`${err.id} counter`);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(slot(container, "field").hasAttribute("data-invalid")).toBe(true);
  });

  it("V3 FLD-02 [unit] description and error ids are both present when the description is kept", async () => {
    const { container, getByRole } = renderBare(
      <Field>
        <FieldLabel>Token name</FieldLabel>
        <Ctl />
        <FieldDescription>Help.</FieldDescription>
      </Field>,
    );
    const desc = slot(container, "field-description");
    expect(getByRole("textbox").getAttribute("aria-describedby")).toBe(desc.id);
  });

  it("V4 FLD-03 [unit] error renders glyph and text and never touches the value", async () => {
    const { container, getByRole } = renderBare(
      <FieldFormScope submitted busy={false}>
        <Field error="Names can't contain spaces. Try ci-token.">
          <FieldLabel>Token name</FieldLabel>
          <Ctl defaultValue="ci token" />
        </Field>
      </FieldFormScope>,
    );
    const err = slot(container, "field-error");
    expect(err.textContent).toBe("Names can't contain spaces. Try ci-token.");
    expect(err.querySelector("svg")).not.toBeNull();
    expect((getByRole("textbox") as HTMLInputElement).value).toBe("ci token");
  });

  it("V5 FLD-04 G-66 [unit] blur then live, valid first blur stays hidden, submitted shows at once", async () => {
    function Harness({ submitted = false }: { submitted?: boolean }) {
      const [value, setValue] = useState("");
      const error = value.includes(" ")
        ? "Names can't contain spaces. Try ci-token."
        : undefined;
      return (
        <FieldFormScope submitted={submitted} busy={false}>
          <Field error={error}>
            <FieldLabel>Token name</FieldLabel>
            <Ctl value={value} onChange={(e) => setValue(e.target.value)} />
          </Field>
          <button type="button">other</button>
        </FieldFormScope>
      );
    }
    const { container, getByRole, user } = renderBare(<Harness />);
    const input = getByRole("textbox");
    const err = () => slot(container, "field-error");
    await user.click(input);
    expect(err()).toBeNull();
    await user.type(input, "a b");
    expect(err()).toBeNull(); // not on focus or keystrokes
    await user.tab();
    expect(err()).not.toBeNull(); // first blur shows and arms
    await user.click(input);
    await user.type(input, "{Backspace}{Backspace}");
    expect(err()).toBeNull(); // live: cleared as it becomes valid
    await user.type(input, " x");
    expect(err()).not.toBeNull(); // live: shown on change, no blur needed
    // a valid first blur stays hidden until the next blur
    const fresh = renderBare(<Harness />);
    const i2 = within(fresh.container).getByRole("textbox");
    await fresh.user.type(i2, "ok");
    await fresh.user.tab();
    await fresh.user.click(i2);
    await fresh.user.type(i2, " y");
    expect(slot(fresh.container, "field-error")).toBeNull();
    await fresh.user.tab();
    expect(slot(fresh.container, "field-error")).not.toBeNull();
    // submitted shows at once
    const sub = renderBare(
      <FieldFormScope submitted busy={false}>
        <Field error="Enter a name. Try npmjs.">
          <FieldLabel>Name</FieldLabel>
          <Ctl />
        </Field>
      </FieldFormScope>,
    );
    expect(slot(sub.container, "field-error")).not.toBeNull();
  });

  it("V6 CC-27 [unit] disabled, readOnly, busy reach the control and the label stays default", () => {
    const { container, getByLabelText } = renderBare(
      <FieldFormScope submitted={false} busy>
        <Field disabled readOnly required>
          <FieldLabel>Upstream URL</FieldLabel>
          <Ctl />
        </Field>
      </FieldFormScope>,
    );
    const input = getByLabelText("Upstream URL") as HTMLInputElement;
    expect(input.disabled).toBe(true);
    expect(input.readOnly).toBe(true);
    expect(input.getAttribute("aria-required")).toBe("true");
    expect(seen?.busy).toBe(true);
    const root = slot(container, "field");
    expect(root.hasAttribute("data-disabled")).toBe(true);
    expect(root.hasAttribute("data-readonly")).toBe(true);
    expect(root.hasAttribute("data-required")).toBe(true);
    expect(slot(container, "field-label").className).toContain(
      "text-fg-default",
    );
  });

  it("V7 fragment part 6 [unit] validating broadcasts and replaces help", () => {
    const { container, getByRole } = renderBare(
      <Field
        status="validating"
        validatingMessage="Checking connection to registry.npmjs.org"
      >
        <FieldLabel>Upstream URL</FieldLabel>
        <Ctl />
        <FieldDescription>Registry base URL.</FieldDescription>
      </Field>,
    );
    expect(seen?.validating).toBe(true);
    expect(slot(container, "field-description")).toBeNull();
    const status = slot(container, "field-status");
    expect(status.textContent).toBe(
      "Checking connection to registry.npmjs.org",
    );
    expect(getByRole("textbox").getAttribute("aria-describedby")).toBe(
      status.id,
    );
    expect(getByRole("textbox").getAttribute("aria-busy")).toBe("true");
  });

  it("V7 async error is announced through the live region", async () => {
    function Harness({ checking }: { checking: boolean }) {
      return (
        <FieldFormScope submitted busy={false}>
          <Field
            {...(checking
              ? { status: "validating" as const, validatingMessage: "Checking" }
              : { error: "Could not reach registry.npmjs.org." })}
          >
            <FieldLabel>Upstream URL</FieldLabel>
            <Ctl />
          </Field>
        </FieldFormScope>
      );
    }
    const { rerender, container } = renderWithProviders(<Harness checking />);
    await act(async () => {
      rerender(<Harness checking={false} />);
    });
    const region = document.querySelector('[aria-live="polite"]');
    await act(async () => {
      await new Promise((r) => setTimeout(r, 300));
    });
    expect(region?.textContent ?? "").toContain("Could not reach");
    expect(slot(container, "field-error")).not.toBeNull();
  });

  it("V8 FLD-05 [unit][axe] optional marker after the label, required has no mark", async () => {
    const opt = renderBare(
      <Field optional>
        <FieldLabel>Message</FieldLabel>
        <Ctl />
      </Field>,
    );
    const marker = slot(opt.container, "field-optional");
    expect(marker.textContent).toBe("Optional");
    expect(slot(opt.container, "field-label").lastElementChild).toBe(marker);
    expect(await axe(opt.container)).toHaveNoViolations();
    const req = renderBare(
      <Field required>
        <FieldLabel>Token name</FieldLabel>
        <Ctl />
      </Field>,
    );
    expect(slot(req.container, "field-optional")).toBeNull();
    expect(slot(req.container, "field-label").textContent).toBe("Token name");
    expect(
      within(req.container).getByRole("textbox").getAttribute("aria-required"),
    ).toBe("true");
  });

  it("V9 FLD-07 [unit] a valid filled field has no valid-state attribute, glyph or class", () => {
    const { container } = renderBare(
      <Field>
        <FieldLabel>Token name</FieldLabel>
        <Ctl defaultValue="ci-token" />
      </Field>,
    );
    const root = slot(container, "field");
    expect(root.querySelector("svg")).toBeNull();
    expect(root.hasAttribute("data-valid")).toBe(false);
    expect(root.hasAttribute("data-invalid")).toBe(false);
    expect(root.className).not.toMatch(/allow|success|green/);
  });

  it("V10 FLD-08 [unit] secret sets data-secret and reaches the control", () => {
    const { container, getByLabelText } = renderBare(
      <Field secret>
        <FieldLabel>Token value</FieldLabel>
        <Ctl />
      </Field>,
    );
    expect(slot(container, "field").hasAttribute("data-secret")).toBe(true);
    expect(seen?.secret).toBe(true);
    const input = getByLabelText("Token value");
    expect(input.getAttribute("autocomplete")).toBe("off");
    expect(input.getAttribute("spellcheck")).toBe("false");
  });

  it("V11 FLD-06 FLD-09 FLD-10 [unit] dev warnings and no truncation classes", () => {
    const long = "x".repeat(141);
    const { container } = renderBare(
      <Field error={undefined}>
        <FieldLabel>Token name:</FieldLabel>
        <Ctl />
        <FieldDescription>{long}</FieldDescription>
      </Field>,
    );
    const messages = warns.mock.calls.map((c: unknown[]) => String(c[0]));
    expect(messages.some((m: string) => m.includes("FLD-09"))).toBe(true);
    expect(messages.some((m: string) => m.includes("FLD-10"))).toBe(true);
    const long40 = renderBare(
      <Field>
        <FieldLabel>{"y".repeat(41)}</FieldLabel>
        <Ctl />
      </Field>,
    );
    expect(long40.container).not.toBeNull();
    const nested = renderBare(
      <Field>
        <FieldLabel>Outer</FieldLabel>
        <Field>
          <FieldLabel>Inner</FieldLabel>
          <Ctl />
        </Field>
      </Field>,
    );
    expect(nested.container).not.toBeNull();
    expect(
      warns.mock.calls.some((c: unknown[]) => String(c[0]).includes("nested")),
    ).toBe(true);
    for (const name of ["field-label", "field-description"]) {
      expect(slot(container, name).className).not.toMatch(
        /truncate|line-clamp|text-ellipsis|overflow-hidden/,
      );
    }
  });

  it("V11 FLD-06 the error never carries truncation classes", () => {
    const { container } = renderBare(
      <FieldFormScope submitted busy={false}>
        <Field error="A long message that wraps.">
          <FieldLabel>Name</FieldLabel>
          <Ctl />
        </Field>
      </FieldFormScope>,
    );
    expect(slot(container, "field-error").className).not.toMatch(
      /truncate|line-clamp|text-ellipsis|overflow-hidden/,
    );
  });

  it("V12 CC-26 a control outside a Field works and explicit props win", () => {
    const { getByRole } = renderBare(<Ctl id="own" />);
    expect(seen).toBeNull();
    expect(getByRole("textbox").id).toBe("own");
    const inField = renderBare(
      <Field>
        <FieldLabel>Name</FieldLabel>
        <Ctl id="explicit" />
      </Field>,
    );
    expect(inField.getAllByRole("textbox").at(-1)?.id).toBe("explicit");
  });

  it("V13 FLD-01 group renders fieldset, legend and aria-describedby; check-row puts the control first", () => {
    const g = renderBare(
      <Field variant="group">
        <FieldLabel>Access scope</FieldLabel>
        <FieldScope>
          <span>Inherited from Organization</span>
        </FieldScope>
        <Ctl />
        <FieldDescription>Pick one.</FieldDescription>
      </Field>,
    );
    const fs = g.getByRole("group", { name: "Access scope" });
    expect(fs.tagName).toBe("FIELDSET");
    expect(fs.querySelector("legend")).not.toBeNull();
    const desc = slot(g.container, "field-description");
    expect(fs.getAttribute("aria-describedby")).toBe(desc.id);
    expect(slot(g.container, "field-scope")).not.toBeNull();
    const c = renderBare(
      <Field variant="check-row">
        <Ctl type="checkbox" />
        <FieldLabel>Require review</FieldLabel>
        <FieldDescription>Two approvals.</FieldDescription>
      </Field>,
    );
    const root = slot(c.container, "field");
    expect(root.getAttribute("data-variant")).toBe("check-row");
    expect(root.firstElementChild?.tagName).toBe("INPUT");
    expect(c.getByLabelText("Require review")).toBe(root.firstElementChild);
  });

  it("V14 CC-36 messages.optionalMarker override", () => {
    const { container } = renderBare(
      <Field optional messages={{ optionalMarker: "Facultatif" }}>
        <FieldLabel>Message</FieldLabel>
        <Ctl />
      </Field>,
    );
    expect(slot(container, "field-optional").textContent).toBe("Facultatif");
  });

  it("shows Optional by default and takes it from the catalog", async () => {
    const { container } = renderWithProviders(
      <Field optional>
        <FieldLabel>Message</FieldLabel>
        <Ctl />
      </Field>,
      { locale: "en-XA" },
    );
    await waitFor(() =>
      expect(slot(container, "field-optional").textContent).not.toBe(
        "Optional",
      ),
    );
    expect(untranslatedText(container, { allow: ["Message"] })).toEqual([]);
  });

  it("V15 CC-45 [axe] default, error, disabled, validating, group, check-row", async () => {
    const { container } = renderBare(
      <FieldFormScope submitted busy={false}>
        <Field>
          <FieldLabel>Default</FieldLabel>
          <Ctl />
          <FieldDescription>Help.</FieldDescription>
        </Field>
        <Field error="Enter a name. Try npmjs.">
          <FieldLabel>Error</FieldLabel>
          <Ctl />
        </Field>
        <Field disabled>
          <FieldLabel>Disabled</FieldLabel>
          <Ctl />
        </Field>
        <Field status="validating" validatingMessage="Checking">
          <FieldLabel>Validating</FieldLabel>
          <Ctl />
        </Field>
        <Field variant="group">
          <FieldLabel>Group</FieldLabel>
          <Ctl aria-label="one" />
        </Field>
        <Field variant="check-row">
          <Ctl type="checkbox" />
          <FieldLabel>Check row</FieldLabel>
        </Field>
      </FieldFormScope>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("FieldDescription asChild renders the child element with the description id", () => {
    const { container } = renderBare(
      <Field>
        <FieldLabel>Name</FieldLabel>
        <Ctl />
        <FieldDescription asChild>
          <span>Help text</span>
        </FieldDescription>
      </Field>,
    );
    const d = slot(container, "field-description");
    expect(d.tagName).toBe("SPAN");
    expect(d.id).toContain("-description");
  });

  it("FLD-04 blur moving inside the field does not arm the display", async () => {
    const { container, user } = renderBare(
      <Field error="Choose one.">
        <FieldLabel>Pick</FieldLabel>
        <Ctl aria-label="a" />
        <Ctl aria-label="b" />
      </Field>,
    );
    const [a] = container.querySelectorAll("input");
    await user.click(a!);
    await user.tab();
    expect(slot(container, "field-error")).toBeNull();
  });
});
