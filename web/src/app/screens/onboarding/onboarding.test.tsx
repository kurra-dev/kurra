import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import type { OnboardingInfo } from "../../lib/types-invites";
import { Onboarding } from "./onboarding";

// The English copy the tests look for, written out so a wording change shows up here.
const t = {
  signedInAs: "Signed in as octo",
  viaGithubNoOrg: "via GitHub, not yet a member of any organization",
  inviteSentence:
    "ada@acme.test invited you to join the Platform tenant as admin.",
  fallbackSentence:
    "An administrator invited you to join the Platform tenant as admin.",
  accept: "Accept invitation",
  createInstead: "Create an organization",
  createSubmit: "Create organization",
  orgLabel: /^Organization name/,
  tenantLabel: /^First tenant name/,
  orgRequired: "Enter an organization name.",
  invalidTitle: "This sign-in link can't be used",
  expiredTitle: "Your sign-in has expired",
  signInAgain: "Sign in again",
  inviteGoneTitle: "This invitation is no longer available",
  acceptFailedTitle: "Couldn't accept the invitation",
  createFailedTitle: "Couldn't create the organization",
  createAnother: "Create a new organization",
  createFirst: "Create your organization",
  noInvite: "No invitation found for this GitHub account",
  seatLimit:
    "This organization has no free seats. Ask an administrator there to make room, then try again.",
};

// A paragraph whose whole text is `text`, even when part of it sits in its own element (the tenant name).
const paragraph = (text: string) => (_: string, el: Element | null) =>
  el?.tagName === "P" && el.textContent === text;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const apiError = (
  status: number,
  code: string,
  message: string,
  fields?: { field: string; message: string }[],
) => json({ error: { code, message, ...(fields ? { fields } : {}) } }, status);

const invite = {
  id: "inv1",
  tenant_name: "Platform",
  role: "admin",
  invited_by_email: "ada@acme.test",
  expires_at: "2099-01-01T00:00:00Z",
};
const base: OnboardingInfo = {
  login: "octo",
  name: "Octo Cat",
  avatar_url: "",
  has_existing_membership: false,
};

interface World {
  info?: OnboardingInfo;
  infoStatus?: number;
  /** Response to POST /oauth/github/onboarding/accept-invite. */
  accept?: () => Response | Promise<Response>;
  /** Response to POST /oauth/github/onboarding. */
  create?: () => Response | Promise<Response>;
}

function stubApi(world: World = {}) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    if (url.pathname === "/oauth/github/onboarding" && method === "GET") {
      if (world.infoStatus)
        return apiError(world.infoStatus, "bad_request", "invalid token");
      return json(world.info ?? base);
    }
    if (
      url.pathname === "/oauth/github/onboarding/accept-invite" &&
      method === "POST"
    )
      return (world.accept ?? (() => json({ ok: true })))();
    if (url.pathname === "/oauth/github/onboarding" && method === "POST")
      return (world.create ?? (() => json({ ok: true })))();
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const posts = (fn: ReturnType<typeof stubApi>, path: string) =>
  fn.mock.calls.filter(
    ([url, init]) =>
      new URL(String(url), "http://x").pathname === path &&
      (init as RequestInit | undefined)?.method === "POST",
  );

const body = (call: unknown[]) =>
  JSON.parse(String((call[1] as RequestInit).body));

function renderOnboarding(token = "tok-1") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Onboarding token={token} />
    </QueryClientProvider>,
  );
}

const realFetch = globalThis.fetch;
const realLocation = window.location;
let assign: ReturnType<typeof vi.fn>;
beforeEach(() => {
  assign = vi.fn();
  Object.defineProperty(window, "location", {
    configurable: true,
    value: { ...realLocation, assign },
  });
});
afterEach(() => {
  vi.stubGlobal("fetch", realFetch);
  Object.defineProperty(window, "location", {
    configurable: true,
    value: realLocation,
  });
});

describe("Onboarding token transport", () => {
  it("reads who the token is with a header, never a URL", async () => {
    const fn = stubApi();
    renderOnboarding("tok-1");
    expect(await screen.findByText(t.signedInAs)).toBeInTheDocument();
    const [url, init] = fn.mock.calls.find(
      ([, i]) => (i as RequestInit | undefined)?.method === "GET",
    )!;
    expect(String(url)).toBe("/oauth/github/onboarding");
    expect((init as RequestInit).headers).toMatchObject({
      "X-Kurra-Token": "tok-1",
    });
  });
});

describe("Onboarding with an invitation", () => {
  it("leads with the invitation, and accepting signs in and enters the app", async () => {
    const fn = stubApi({ info: { ...base, pending_invite: invite } });
    const { user } = renderOnboarding();
    expect(await screen.findByText(t.signedInAs)).toBeInTheDocument();
    expect(screen.getByText(paragraph(t.inviteSentence))).toBeInTheDocument();
    expect(screen.getByText("Platform")).toHaveAttribute(
      "data-slot",
      "tenant-name",
    );
    // The create form stays hidden until asked for.
    expect(screen.queryByLabelText(t.orgLabel)).toBeNull();

    await user.click(screen.getByRole("button", { name: t.accept }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/dashboard/"));
    const sent = posts(fn, "/oauth/github/onboarding/accept-invite");
    expect(sent).toHaveLength(1);
    expect(body(sent[0]!)).toEqual({ token: "tok-1", invite_id: "inv1" });
  });

  it("names an administrator when the inviter is unknown", async () => {
    stubApi({
      info: {
        ...base,
        pending_invite: { ...invite, invited_by_email: undefined },
      },
    });
    renderOnboarding();
    expect(
      await screen.findByText(paragraph(t.fallbackSentence)),
    ).toBeInTheDocument();
  });

  it("cannot be submitted twice while the request is in flight or after it succeeded", async () => {
    let release: (r: Response) => void = () => {};
    const fn = stubApi({
      info: { ...base, pending_invite: invite },
      accept: () => new Promise<Response>((resolve) => (release = resolve)),
    });
    const { user } = renderOnboarding();
    const button = await screen.findByRole("button", { name: t.accept });
    await user.click(button);
    await user.click(button);
    expect(posts(fn, "/oauth/github/onboarding/accept-invite")).toHaveLength(1);
    expect(
      screen.getByRole("button", { name: t.createInstead }),
    ).toBeDisabled();
    release(json({ ok: true }));
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    await user.click(screen.getByRole("button", { name: t.accept }));
    expect(posts(fn, "/oauth/github/onboarding/accept-invite")).toHaveLength(1);
  });

  it("offers the create form when the invitation is gone (404)", async () => {
    stubApi({
      info: { ...base, pending_invite: invite },
      accept: () => apiError(404, "not_found", "gone"),
    });
    const { user } = renderOnboarding();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.inviteGoneTitle)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: t.accept })).toBeNull();
    expect(screen.getByLabelText(t.orgLabel)).toBeInTheDocument();
    expect(assign).not.toHaveBeenCalled();
  });

  it("shows the server's readable message for a missing verified email (403) and allows a retry", async () => {
    stubApi({
      info: { ...base, pending_invite: invite },
      accept: () =>
        apiError(
          403,
          "forbidden",
          "Verify an email address on your GitHub account, then try again.",
        ),
    });
    const { user } = renderOnboarding();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.acceptFailedTitle)).toBeInTheDocument();
    expect(
      screen.getByText(
        "Verify an email address on your GitHub account, then try again.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: t.accept })).toBeEnabled();
  });

  it("explains a seat limit (403 quota_exceeded)", async () => {
    stubApi({
      info: { ...base, pending_invite: invite },
      accept: () => apiError(403, "quota_exceeded", "seat limit"),
    });
    const { user } = renderOnboarding();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.seatLimit)).toBeInTheDocument();
  });

  it("sends an expired token (422) back to sign-in", async () => {
    stubApi({
      info: { ...base, pending_invite: invite },
      accept: () => apiError(422, "validation_error", "token expired"),
    });
    const { user } = renderOnboarding();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.expiredTitle)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: t.signInAgain }));
    expect(assign).toHaveBeenCalledWith("/dashboard/sign-in");
  });

  it("reveals the create form from the secondary action", async () => {
    const fn = stubApi({
      info: { ...base, pending_invite: invite },
    });
    const { user } = renderOnboarding();
    await user.click(
      await screen.findByRole("button", { name: t.createInstead }),
    );
    expect(screen.getByLabelText(t.orgLabel)).toBeInTheDocument();
    // The invitation stays available above the form.
    expect(screen.getByRole("button", { name: t.accept })).toBeInTheDocument();
    await user.type(screen.getByLabelText(t.orgLabel), "Mine");
    await user.click(screen.getByRole("button", { name: t.createSubmit }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/dashboard/"));
    expect(body(posts(fn, "/oauth/github/onboarding")[0]!)).toEqual({
      token: "tok-1",
      org_name: "Mine",
      tenant_name: "Production",
    });
  });

  it("has no axe violations", async () => {
    stubApi({ info: { ...base, pending_invite: invite } });
    const { container } = renderOnboarding();
    await screen.findByText(t.signedInAs);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Onboarding without an invitation", () => {
  it("shows the create form with the first tenant defaulting to Production", async () => {
    stubApi();
    renderOnboarding();
    expect(
      await screen.findByRole("heading", { level: 1, name: t.createFirst }),
    ).toBeInTheDocument();
    expect(screen.getByText(t.viaGithubNoOrg)).toBeInTheDocument();
    expect(screen.getByLabelText(t.tenantLabel)).toHaveValue("Production");
    expect(
      screen.queryByRole("button", { name: t.accept }),
    ).not.toBeInTheDocument();
  });

  it("creates the organization and enters the app", async () => {
    const fn = stubApi();
    const { user } = renderOnboarding();
    await user.type(await screen.findByLabelText(t.orgLabel), "  Acme Corp ");
    await user.click(screen.getByRole("button", { name: t.createSubmit }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/dashboard/"));
    expect(body(posts(fn, "/oauth/github/onboarding")[0]!)).toEqual({
      token: "tok-1",
      org_name: "Acme Corp",
      tenant_name: "Production",
    });
  });

  it("asks for an organization name before sending anything", async () => {
    const fn = stubApi();
    const { user } = renderOnboarding();
    await user.click(
      await screen.findByRole("button", { name: t.createSubmit }),
    );
    expect(await screen.findByText(t.orgRequired)).toBeInTheDocument();
    expect(posts(fn, "/oauth/github/onboarding")).toHaveLength(0);
  });

  it("shows field errors from the server against their fields and stays usable", async () => {
    stubApi({
      create: () =>
        apiError(422, "validation_error", "invalid", [
          { field: "org_name", message: "That name is taken." },
        ]),
    });
    const { user } = renderOnboarding();
    await user.type(await screen.findByLabelText(t.orgLabel), "Acme");
    await user.click(screen.getByRole("button", { name: t.createSubmit }));
    expect(await screen.findByText("That name is taken.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: t.createSubmit })).toBeEnabled();
    expect(assign).not.toHaveBeenCalled();
  });

  it("shows the readable message for a missing verified email (403)", async () => {
    stubApi({
      create: () =>
        apiError(403, "forbidden", "Verify an email on your GitHub account."),
    });
    const { user } = renderOnboarding();
    await user.type(await screen.findByLabelText(t.orgLabel), "Acme");
    await user.click(screen.getByRole("button", { name: t.createSubmit }));
    expect(await screen.findByText(t.createFailedTitle)).toBeInTheDocument();
    expect(
      screen.getByText("Verify an email on your GitHub account."),
    ).toBeInTheDocument();
  });

  it("sends a refused token (422 without fields) back to sign-in", async () => {
    stubApi({
      create: () => apiError(422, "validation_error", "token already used"),
    });
    const { user } = renderOnboarding();
    await user.type(await screen.findByLabelText(t.orgLabel), "Acme");
    await user.click(screen.getByRole("button", { name: t.createSubmit }));
    expect(await screen.findByText(t.expiredTitle)).toBeInTheDocument();
  });

  it("uses the other-organization wording for someone who already belongs to one", async () => {
    stubApi({ info: { ...base, has_existing_membership: true } });
    renderOnboarding();
    expect(
      await screen.findByRole("heading", { level: 1, name: t.createAnother }),
    ).toBeInTheDocument();
    expect(screen.getByText("via GitHub")).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderOnboarding();
    await screen.findByLabelText(t.orgLabel);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Onboarding on an invite-only deployment", () => {
  const noCreate = { ...base, can_create_organization: false };

  it("shows a notice and no create form when there is no invitation", async () => {
    stubApi({ info: noCreate });
    renderOnboarding();
    expect(
      await screen.findByRole("heading", { level: 1, name: t.noInvite }),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText(t.orgLabel)).toBeNull();
    expect(screen.queryByRole("button", { name: t.createSubmit })).toBeNull();
  });

  it("offers only the invitation when there is one", async () => {
    stubApi({ info: { ...noCreate, pending_invite: invite } });
    renderOnboarding();
    expect(
      await screen.findByRole("button", { name: t.accept }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: t.createInstead })).toBeNull();
    expect(screen.queryByLabelText(t.orgLabel)).toBeNull();
  });

  it("does not offer the create form once the invitation is gone", async () => {
    stubApi({
      info: { ...noCreate, pending_invite: invite },
      accept: () => apiError(404, "not_found", "gone"),
    });
    const { user } = renderOnboarding();
    await user.click(await screen.findByRole("button", { name: t.accept }));
    expect(await screen.findByText(t.inviteGoneTitle)).toBeInTheDocument();
    expect(screen.queryByLabelText(t.orgLabel)).toBeNull();
    expect(
      screen.getByRole("heading", { name: t.noInvite }),
    ).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stubApi({ info: noCreate });
    const { container } = renderOnboarding();
    await screen.findByText(t.noInvite);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Onboarding with a link that cannot be used", () => {
  it("shows a friendly state with a way back to sign-in for a refused token", async () => {
    stubApi({ infoStatus: 400 });
    const { user, container } = renderOnboarding();
    expect(await screen.findByText(t.invalidTitle)).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
    await user.click(screen.getByRole("button", { name: t.signInAgain }));
    expect(assign).toHaveBeenCalledWith("/dashboard/sign-in");
  });

  it("shows the same state without calling the server when there is no token", async () => {
    const fn = stubApi();
    renderOnboarding("");
    expect(await screen.findByText(t.invalidTitle)).toBeInTheDocument();
    expect(fn).not.toHaveBeenCalled();
  });
});
