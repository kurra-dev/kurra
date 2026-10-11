import { type ReactElement } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

import { Checkbox } from "@/components/checkbox";
import { RadioGroup, Radio } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Slider } from "@/components/slider";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import { Field, FieldDescription, FieldFormScope, FieldLabel } from "./index";

// CC-26, FCC-04, R-11: every value control reads the Field, explicit props win, ids join in order.
let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  vi.spyOn(console, "warn").mockImplementation(() => {});
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
  Element.prototype.scrollIntoView ??= () => {};
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled();
  vi.restoreAllMocks();
});

const idsOf = (el: Element) =>
  (el.getAttribute("aria-describedby") ?? "").split(" ").filter(Boolean);

function inField(
  control: ReactElement,
  props: Partial<React.ComponentProps<typeof Field>> = {},
  submitted = true,
) {
  return renderWithProviders(
    <FieldFormScope submitted={submitted} busy={false}>
      <Field {...(props as object)}>
        <FieldLabel>Display name</FieldLabel>
        <FieldDescription>Shown in the audit log.</FieldDescription>
        {control}
      </Field>
    </FieldFormScope>,
  );
}

describe("field integration: TextInput", () => {
  it("takes id, required and invalid from the Field, and names the input by the label", async () => {
    const { container } = inField(<TextInput />, {
      required: true,
      error: "Enter a name",
    });
    const input = screen.getByRole("textbox", { name: "Display name" });
    const label = container.querySelector("label");
    expect(input.id).toBe(label?.getAttribute("for"));
    expect(input).toHaveAttribute("aria-required", "true");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toBeRequired();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("describes with the description when there is no error, then the error, then the consumer's own ids", () => {
    const first = inField(<TextInput aria-describedby="mine" />, {}, false);
    const input = screen.getByRole("textbox");
    expect(idsOf(input)).toEqual([
      expect.stringMatching(/-description$/),
      "mine",
    ]);
    first.unmount();
    inField(<TextInput aria-describedby="mine" />, { error: "Bad" });
    expect(idsOf(screen.getByRole("textbox"))).toEqual([
      expect.stringMatching(/-message$/),
      "mine",
    ]);
  });

  it("lets explicit id, invalid, disabled and readOnly win over the Field", () => {
    inField(<TextInput id="mine" invalid={false} readOnly={false} />, {
      error: "Bad",
      readOnly: true,
    });
    const input = screen.getByRole("textbox");
    expect(input.id).toBe("mine");
    expect(input).not.toHaveAttribute("aria-invalid");
    expect(input).not.toHaveAttribute("readonly");
  });

  it("inherits disabled and readOnly, and works standalone", () => {
    const one = inField(<TextInput />, { disabled: true });
    expect(screen.getByRole("textbox")).toBeDisabled();
    one.unmount();
    const two = inField(<TextInput />, { readOnly: true });
    expect(screen.getByRole("textbox")).toHaveAttribute("readonly");
    two.unmount();
    renderWithProviders(<TextInput aria-label="Solo" />);
    const solo = screen.getByRole("textbox", { name: "Solo" });
    expect(solo).not.toHaveAttribute("aria-describedby");
    expect(solo.id).not.toBe("");
  });
});

describe("field integration: Textarea", () => {
  it("orders the Field id, then the counter, then the consumer's ids", () => {
    inField(
      <Textarea limit={10} defaultValue="123456789" aria-describedby="mine" />,
      {
        error: "Bad",
        required: true,
      },
    );
    const box = screen.getByRole("textbox", { name: "Display name" });
    const ids = idsOf(box);
    expect(ids[0]).toMatch(/-message$/);
    expect(ids[ids.length - 1]).toBe("mine");
    expect(ids.length).toBe(3);
    expect(box).toHaveAttribute("aria-invalid", "true");
    expect(box).toHaveAttribute("aria-required", "true");
  });

  it("lets an explicit id win", () => {
    inField(<Textarea id="own" />);
    expect(screen.getByRole("textbox").id).toBe("own");
  });
});

describe("field integration: Select", () => {
  const select = (props: React.ComponentProps<typeof SelectTrigger> = {}) => (
    <Select>
      <SelectTrigger placeholder="Choose a role" {...props} />
      <SelectContent>
        <SelectItem value="a">Read only</SelectItem>
        <SelectItem value="b">Member</SelectItem>
        <SelectItem value="c">Auditor</SelectItem>
        <SelectItem value="d">Security manager</SelectItem>
        <SelectItem value="e">Admin</SelectItem>
      </SelectContent>
    </Select>
  );

  it("takes id, describedby and invalid from the Field", () => {
    const { container } = inField(select({ "aria-describedby": "mine" }), {
      error: "Pick one",
      required: true,
    });
    const trigger = screen.getByRole("combobox", { name: /Display name/ });
    expect(trigger.id).toBe(
      container.querySelector("label")?.getAttribute("for"),
    );
    expect(trigger).toHaveAttribute("aria-invalid", "true");
    expect(trigger).toHaveAttribute("aria-required", "true");
    expect(idsOf(trigger)).toEqual([
      expect.stringMatching(/-message$/),
      "mine",
    ]);
  });

  it("lets explicit props win and inherits disabled", () => {
    const one = inField(select({ id: "own", invalid: false }), {
      error: "Pick one",
    });
    const trigger = screen.getByRole("combobox");
    expect(trigger.id).toBe("own");
    expect(trigger).not.toHaveAttribute("aria-invalid");
    one.unmount();
    inField(select(), { disabled: true });
    expect(screen.getByRole("combobox")).toBeDisabled();
  });
});

describe("field integration: Checkbox", () => {
  it("in a check-row Field: id, describedby order description, own description, consumer", () => {
    const { container } = inField(
      <Checkbox description="Own help" aria-describedby="mine">
        Send digest
      </Checkbox>,
      { variant: "check-row", error: "Confirm", required: true },
    );
    const box = screen.getByRole("checkbox");
    expect(box.id).toBe(container.querySelector("label")?.getAttribute("for"));
    const ids = idsOf(box);
    expect(ids[0]).toMatch(/-message$/);
    expect(ids[1]).toMatch(/-description$/);
    expect(ids[2]).toBe("mine");
    expect(box).toHaveAttribute("aria-invalid", "true");
    expect(box).toHaveAttribute("aria-required", "true");
  });

  it("inherits disabled and readOnly, and lets an explicit prop win", () => {
    const one = inField(<Checkbox>Send digest</Checkbox>, {
      variant: "check-row",
      disabled: true,
    });
    expect(screen.getByRole("checkbox")).toHaveAttribute("data-disabled");
    one.unmount();
    const two = inField(<Checkbox readOnly={false}>Send digest</Checkbox>, {
      variant: "check-row",
      readOnly: true,
    });
    expect(screen.getByRole("checkbox")).not.toHaveAttribute("aria-readonly");
    two.unmount();
    inField(<Checkbox>Send digest</Checkbox>, {
      variant: "check-row",
      readOnly: true,
    });
    expect(screen.getByRole("checkbox")).toHaveAttribute(
      "aria-readonly",
      "true",
    );
  });
});

describe("field integration: RadioGroup", () => {
  it("takes describedby, invalid, required and the id from the Field", () => {
    const { container } = inField(
      <RadioGroup aria-label="Scope" aria-describedby="mine">
        <Radio value="a">Organization</Radio>
        <Radio value="b">Tenant</Radio>
      </RadioGroup>,
      { error: "Pick one", required: true },
    );
    const group = screen.getByRole("radiogroup");
    expect(group.id).not.toBe("");
    expect(container.querySelector("label")?.getAttribute("for")).toBe(
      group.id,
    );
    expect(idsOf(group)).toEqual([expect.stringMatching(/-message$/), "mine"]);
    expect(group).toHaveAttribute("aria-invalid", "true");
    expect(group).toHaveAttribute("data-required");
  });

  it("lets explicit props win and inherits disabled", () => {
    const one = inField(
      <RadioGroup aria-label="Scope" invalid={false} id="own">
        <Radio value="a">Organization</Radio>
        <Radio value="b">Tenant</Radio>
      </RadioGroup>,
      { error: "Pick one" },
    );
    const group = screen.getByRole("radiogroup");
    expect(group.id).toBe("own");
    expect(group).not.toHaveAttribute("aria-invalid");
    one.unmount();
    inField(
      <RadioGroup aria-label="Scope">
        <Radio value="a">Organization</Radio>
        <Radio value="b">Tenant</Radio>
      </RadioGroup>,
      { disabled: true },
    );
    expect(screen.getAllByRole("radio")[0]).toBeDisabled();
  });
});

describe("field integration: Slider", () => {
  const slider = (
    props: { "aria-describedby"?: string; disabled?: boolean } = {},
  ) => (
    <Slider
      aria-label="Text size"
      min={12}
      max={18}
      defaultValue={14}
      formatValue={(v) => `${v} px`}
      {...props}
    />
  );

  it("describes and invalidates the thumb from the Field", () => {
    inField(slider({ "aria-describedby": "mine" }), { error: "Too small" });
    const thumb = screen.getByRole("slider");
    expect(idsOf(thumb)).toEqual([expect.stringMatching(/-message$/), "mine"]);
    expect(thumb).toHaveAttribute("aria-invalid", "true");
  });

  it("inherits disabled and lets an explicit value win", () => {
    const one = inField(slider(), { disabled: true });
    expect(screen.getByRole("slider")).toHaveAttribute("aria-disabled", "true");
    one.unmount();
    inField(slider({ disabled: false }), { disabled: true });
    expect(screen.getByRole("slider")).not.toHaveAttribute("aria-disabled");
  });
});
