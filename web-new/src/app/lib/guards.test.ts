import { QueryClient } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";

import { NetworkError } from "./api";
import {
  ensureMe,
  leaveSignInIfSignedIn,
  leaveToSignIn,
  requirePermission,
} from "./guards";
import { signInUrl } from "./paths";

const me = {
  user_id: "u1",
  role: "admin",
  permissions: [],
  tenant: { id: "t1", name: "Acme", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme Org" },
};
const client = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false } } });

afterEach(() => vi.unstubAllGlobals());

describe("ensureMe", () => {
  it("returns the identity on 200", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify(me), {
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    await expect(ensureMe(client())).resolves.toEqual(me);
  });

  it("returns null on 401", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response(null, { status: 401 })),
    );
    await expect(ensureMe(client())).resolves.toBeNull();
  });

  it("throws when the network fails, so the router shows the unavailable page", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("down")));
    await expect(ensureMe(client())).rejects.toBeInstanceOf(NetworkError);
  });

  it("throws on a server error instead of treating it as signed out", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response(null, { status: 503 })),
    );
    await expect(ensureMe(client())).rejects.toMatchObject({ status: 503 });
  });
});

describe("requirePermission", () => {
  const person = { ...me, permissions: ["governance:read"] };

  it("passes when the person has the permission", () => {
    expect(() => requirePermission(person, "governance:read")).not.toThrow();
  });

  it("throws a 403 that names the permission and the area", () => {
    expect(() =>
      requirePermission(person, "org_tenants:read", "organization.tenants"),
    ).toThrowError(
      expect.objectContaining({
        status: 403,
        permission: "org_tenants:read",
        navId: "organization.tenants",
      }),
    );
  });
});

describe("sign-in hand-off", () => {
  it("builds /dashboard-new/sign-in?next= with the encoded app path", () => {
    expect(signInUrl("/dashboard-new/packages?q=lodash&ecosystem=npm")).toBe(
      "/dashboard-new/sign-in?next=%2Fdashboard-new%2Fpackages%3Fq%3Dlodash%26ecosystem%3Dnpm",
    );
  });

  it.each([
    "//evil.com",
    "/\\evil.com",
    "https://evil.com",
    "javascript:alert(1)",
    "/oauth/github/login",
    "/api/v1/me",
    "/dashboard-new/../oauth/logout",
    "/dashboard-new/sign-in?next=/dashboard-new/",
  ])("drops an unsafe or out-of-console next: %s", (bad) => {
    expect(signInUrl(bad)).toBe("/dashboard-new/sign-in");
  });

  it("navigates the window to it, prefixing the base path", () => {
    const loc = { href: "" };
    vi.stubGlobal("location", loc);
    leaveToSignIn("/packages?q=x");
    expect(loc.href).toBe(
      "/dashboard-new/sign-in?next=%2Fdashboard-new%2Fpackages%3Fq%3Dx",
    );
  });
});

describe("leaveSignInIfSignedIn", () => {
  const signedIn = () =>
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify(me), {
          headers: { "content-type": "application/json" },
        }),
      ),
    );

  it("stays on the page when there is no session", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response(null, { status: 401 })),
    );
    await expect(
      leaveSignInIfSignedIn(client(), "/dashboard-new/packages"),
    ).resolves.toBeUndefined();
  });

  it("stays on the page when the identity call fails for another reason", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("down")));
    await expect(
      leaveSignInIfSignedIn(client(), undefined),
    ).resolves.toBeUndefined();
  });

  it("sends a signed-in person to next with a full navigation", () => {
    signedIn();
    const replace = vi.fn();
    vi.stubGlobal("location", { replace });
    void leaveSignInIfSignedIn(client(), "/dashboard-new/packages?q=x");
    return vi.waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/dashboard-new/packages?q=x"),
    );
  });

  it("sends a signed-in person with no next to the app's home", async () => {
    signedIn();
    await expect(
      leaveSignInIfSignedIn(client(), undefined),
    ).rejects.toMatchObject({ options: { to: "/" } });
  });
});
