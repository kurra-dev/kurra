import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { CreateEditDialog } from "@/components/create-edit-form";
import { renderWithProviders } from "@/test/render";

import { APIError } from "../../lib/api";
import { TokenLifetimeField } from "./token-lifetime-field";
import {
  lifetimeMessages as m,
  lifetimeServerError,
  validateLifetime,
  type TokenLifetimePolicy,
} from "./token-lifetime";

const policy: TokenLifetimePolicy = { defaultDays: 30, ceilingDays: 90 };
const form = (days: string) => {
  const f = new FormData();
  f.set("days", days);
  return f;
};

describe("token lifetime field", () => {
  it("validates against the ceiling and the minimum", () => {
    expect(validateLifetime(form("30"), policy)).toEqual({});
    expect(validateLifetime(form("90"), policy)).toEqual({});
    expect(validateLifetime(form("91"), policy)).toEqual({
      days: m.aboveCeiling(90),
    });
    expect(validateLifetime(form("0"), policy)).toEqual({ days: m.belowMin });
    expect(validateLifetime(form(""), policy)).toEqual({ days: m.required });
    expect(validateLifetime(form("1.5"), policy)).toEqual({ days: m.whole });
    expect(
      validateLifetime(form("5000"), { defaultDays: null, ceilingDays: null }),
    ).toEqual({});
    // No default configured: blank means no expiry.
    expect(
      validateLifetime(form(""), { defaultDays: null, ceilingDays: null }),
    ).toEqual({});
  });

  it("maps a server rejection to the field", () => {
    const rejected = new APIError(422, "validation_error", "too long", [
      { field: "expires_in_days", message: "must be at most 90" },
    ]);
    expect(lifetimeServerError(rejected)).toEqual({
      days: "must be at most 90",
    });
    expect(
      lifetimeServerError(new APIError(500, "internal", "boom")),
    ).toBeNull();
  });

  it("shows the default and the helper text with the ceiling", async () => {
    renderWithProviders(
      <CreateEditDialog
        defaultOpen
        title="Create personal token"
        fieldCount={1}
        scope="Tenant platform-team"
        submitLabel="Create token"
        validate={(v) => validateLifetime(v, policy)}
        onSubmit={() => ({ ok: true, message: "ok" })}
      >
        <TokenLifetimeField policy={policy} />
      </CreateEditDialog>,
    );
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("textbox", { name: /Expires in/ }),
    ).toHaveValue("30");
    expect(dialog).toHaveTextContent(m.helper(policy));
  });
});
