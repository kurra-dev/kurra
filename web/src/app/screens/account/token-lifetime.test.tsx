import { renderHook, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeAll, describe, expect, it, vi } from "vitest";

import { CreateEditDialog } from "@/components/create-edit-form";
import { AppProviders } from "@/lib/app-providers";
import { renderWithProviders } from "@/test/render";

import { APIError } from "../../lib/api";
import type { Me } from "../../lib/types";
import { useLifetimeMessages, type LifetimeMessages } from "./account.messages";
import { TokenLifetimeField } from "./token-lifetime-field";
import {
  lifetimeFromForm,
  lifetimeServerError,
  policyFromMe,
  validateDays,
  validateLifetime,
  type TokenLifetimePolicy,
} from "./token-lifetime";

const capped: TokenLifetimePolicy = { defaultDays: 30, ceilingDays: 90 };
const open: TokenLifetimePolicy = { defaultDays: 90, ceilingDays: null };
const form = (fields: Record<string, string>) => {
  const f = new FormData();
  for (const [k, v] of Object.entries(fields)) f.set(k, v);
  return f;
};

let m: LifetimeMessages;
beforeAll(() => {
  const { result } = renderHook(() => useLifetimeMessages(), {
    wrapper: ({ children }) => <AppProviders>{children}</AppProviders>,
  });
  m = result.current;
});

describe("token lifetime policy", () => {
  const me = (token_lifetime: Me["token_lifetime"]) =>
    ({ token_lifetime }) as Me;

  it("reads the default and, when there is one, the maximum", () => {
    expect(policyFromMe(me({ default_days: 14, max_days: 14 }))).toEqual({
      defaultDays: 14,
      ceilingDays: 14,
    });
    expect(policyFromMe(me({ default_days: 90 }))).toEqual({
      defaultDays: 90,
      ceilingDays: null,
    });
  });

  it("falls back to 90 days with no maximum when the server says nothing", () => {
    expect(policyFromMe(me(undefined))).toEqual(open);
  });
});

describe("token lifetime validation", () => {
  it("checks the ceiling, the minimum and whole days", () => {
    expect(validateLifetime(form({ days: "30" }), capped, m)).toEqual({});
    expect(validateLifetime(form({ days: "90" }), capped, m)).toEqual({});
    expect(validateLifetime(form({ days: "91" }), capped, m)).toEqual({
      days: "Enter at most 90 days.",
    });
    expect(validateLifetime(form({ days: "0" }), capped, m)).toEqual({
      days: "Enter at least 1 day.",
    });
    expect(validateLifetime(form({ days: "" }), capped, m)).toEqual({
      days: "Enter a number of days.",
    });
    expect(validateLifetime(form({ days: "1.5" }), capped, m)).toEqual({
      days: "Enter a whole number of days.",
    });
  });

  it("allows any number of days when no maximum is set, but not a blank one", () => {
    expect(validateLifetime(form({ days: "5000" }), open, m)).toEqual({});
    expect(validateLifetime(form({ days: "" }), open, m)).toEqual({
      days: "Enter a number of days.",
    });
  });

  it("uses the singular when the limit is 1 day", () => {
    expect(
      validateLifetime(
        form({ days: "2" }),
        { defaultDays: 1, ceilingDays: 1 },
        m,
      ),
    ).toEqual({ days: "Enter at most 1 day." });
  });

  it("validates days on their own for a form that isn't a create form", () => {
    expect(validateDays(null, capped, m)).toBe("Enter a number of days.");
    expect(validateDays(7, capped, m)).toBeNull();
  });

  it("maps a server rejection to the field in Kurra's own words", () => {
    for (const field of ["expires_in_days", "never_expires"]) {
      const rejected = new APIError(422, "validation_error", "no", [
        { field, message: "not allowed" },
      ]);
      expect(lifetimeServerError(rejected, m)).toEqual({
        days: "Enter a number of days within the limit set by your organization or tenant.",
      });
    }
    expect(
      lifetimeServerError(new APIError(500, "internal", "boom"), m),
    ).toBeNull();
  });
});

describe("what the form chose", () => {
  it("sends the days, or nothing when blank", () => {
    expect(lifetimeFromForm(form({ days: "45" }), capped)).toEqual({
      days: 45,
    });
    expect(lifetimeFromForm(form({ days: "" }), capped)).toEqual({});
  });

  it("sends never expires only while no maximum is set", () => {
    expect(lifetimeFromForm(form({ never: "true" }), open)).toEqual({
      neverExpires: true,
    });
    expect(
      lifetimeFromForm(form({ never: "true", days: "10" }), capped),
    ).toEqual({ days: 10 });
  });
});

function Harness({
  policy,
  onSubmit = () => ({ ok: true as const, message: "ok" }),
}: {
  policy: TokenLifetimePolicy;
  onSubmit?: (values: FormData) => { ok: true; message: string };
}) {
  return (
    <CreateEditDialog
      defaultOpen
      title="Create personal token"
      fieldCount={1}
      scope="Tenant platform-team"
      submitLabel="Create token"
      validate={(v) => validateLifetime(v, policy, m)}
      onSubmit={onSubmit}
    >
      <TokenLifetimeField policy={policy} />
    </CreateEditDialog>
  );
}

describe("token lifetime field", () => {
  it("shows the default and the helper text with the ceiling, and no never-expires choice", async () => {
    renderWithProviders(<Harness policy={capped} />);
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("textbox", { name: /Days until expiry/ }),
    ).toHaveValue("30");
    expect(dialog).toHaveTextContent(
      "Tokens can last up to 90 days, a limit set by your organization or tenant. The default is 30 days.",
    );
    expect(
      within(dialog).queryByRole("checkbox", { name: "Never expires" }),
    ).toBeNull();
  });

  it("says the default, and offers never expires, when no maximum is set", async () => {
    renderWithProviders(<Harness policy={open} />);
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("textbox", { name: /Days until expiry/ }),
    ).toHaveValue("90");
    expect(dialog).toHaveTextContent(
      "The default is 90 days. Your organization hasn't set a longest lifetime.",
    );
    expect(
      within(dialog).getByRole("checkbox", { name: "Never expires" }),
    ).not.toBeChecked();
  });

  it("takes the days field away, rather than greying it out, when never expires is chosen", async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn(() => ({ ok: true as const, message: "ok" }));
    renderWithProviders(<Harness policy={open} onSubmit={onSubmit} />);
    const dialog = await screen.findByRole("dialog");
    await user.click(
      within(dialog).getByRole("checkbox", { name: "Never expires" }),
    );
    expect(
      within(dialog).queryByRole("textbox", { name: /Days until expiry/ }),
    ).toBeNull();

    await user.click(
      within(dialog).getByRole("button", { name: "Create token" }),
    );
    expect(onSubmit).toHaveBeenCalledTimes(1);
    const values = (onSubmit.mock.calls[0] as unknown as [FormData])[0];
    expect(lifetimeFromForm(values, open)).toEqual({ neverExpires: true });
  });
});
