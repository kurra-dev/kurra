import { renderHook, screen, within } from "@testing-library/react";
import { beforeAll, describe, expect, it } from "vitest";

import { CreateEditDialog } from "@/components/create-edit-form";
import { AppProviders } from "@/lib/app-providers";
import { renderWithProviders } from "@/test/render";

import { APIError } from "../../lib/api";
import { useLifetimeMessages, type LifetimeMessages } from "./account.messages";
import { TokenLifetimeField } from "./token-lifetime-field";
import {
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

let m: LifetimeMessages;
beforeAll(() => {
  const { result } = renderHook(() => useLifetimeMessages(), {
    wrapper: ({ children }) => <AppProviders>{children}</AppProviders>,
  });
  m = result.current;
});

describe("token lifetime field", () => {
  it("validates against the ceiling and the minimum", () => {
    expect(validateLifetime(form("30"), policy, m)).toEqual({});
    expect(validateLifetime(form("90"), policy, m)).toEqual({});
    expect(validateLifetime(form("91"), policy, m)).toEqual({
      days: "Enter at most 90 days.",
    });
    expect(validateLifetime(form("0"), policy, m)).toEqual({
      days: "Enter at least 1 day.",
    });
    expect(validateLifetime(form(""), policy, m)).toEqual({
      days: "Enter a number of days.",
    });
    expect(validateLifetime(form("1.5"), policy, m)).toEqual({
      days: "Enter a whole number of days.",
    });
    expect(
      validateLifetime(
        form("5000"),
        { defaultDays: null, ceilingDays: null },
        m,
      ),
    ).toEqual({});
    // No default configured: blank means no expiry.
    expect(
      validateLifetime(form(""), { defaultDays: null, ceilingDays: null }, m),
    ).toEqual({});
  });

  it("uses the singular when the limit is 1 day", () => {
    expect(
      validateLifetime(form("2"), { defaultDays: 1, ceilingDays: 1 }, m),
    ).toEqual({ days: "Enter at most 1 day." });
  });

  it("maps a server rejection to the field in kurra's own words", () => {
    const rejected = new APIError(422, "validation_error", "too long", [
      { field: "expires_in_days", message: "must be at most 90" },
    ]);
    expect(lifetimeServerError(rejected, m)).toEqual({
      days: "Enter a number of days within the limit set by your organization or tenant.",
    });
    expect(
      lifetimeServerError(new APIError(500, "internal", "boom"), m),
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
        validate={(v) => validateLifetime(v, policy, m)}
        onSubmit={() => ({ ok: true, message: "ok" })}
      >
        <TokenLifetimeField policy={policy} />
      </CreateEditDialog>,
    );
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("textbox", { name: /Days until expiry/ }),
    ).toHaveValue("30");
    expect(dialog).toHaveTextContent(
      "Tokens can last up to 90 days, a limit set by your organization or tenant. The default is 30 days.",
    );
  });

  it("says a blank field means no expiry when no limit is set", async () => {
    renderWithProviders(
      <CreateEditDialog
        defaultOpen
        title="Create personal token"
        fieldCount={1}
        scope="Tenant platform-team"
        submitLabel="Create token"
        validate={() => ({})}
        onSubmit={() => ({ ok: true, message: "ok" })}
      >
        <TokenLifetimeField policy={{ defaultDays: null, ceilingDays: null }} />
      </CreateEditDialog>,
    );
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent(
      "Optional. Leave blank for a token that doesn't expire.",
    );
  });
});
