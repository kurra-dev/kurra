import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { Registry } from "../../lib/types-registries";
import { HostnamesDrawer } from "./hostnames-drawer";
import type { RegistryHostname } from "./hostnames-model";
import {
  AT,
  calls,
  failure,
  reg,
  stubRegistriesApi,
  type RegistryWorld,
} from "./registries-stub";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["registries:read", "registries:admin", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};

const host = (
  hostname: string,
  over: Partial<RegistryHostname> = {},
): RegistryHostname => ({
  hostname,
  kind: "custom",
  primary: false,
  created_at: AT,
  ...over,
});

const PLATFORM = host("hub.registry.example.com", { kind: "platform" });
const PRIMARY = host("docker.acme.com", {
  primary: true,
  verified_at: AT,
});
const OLD = host("old.acme.com", { verified_at: AT });

function dockerHub(hostnames: RegistryHostname[]): Registry {
  return reg({
    id: "hub",
    ecosystem: "docker",
    display_name: "Docker Hub",
    slug: "hub",
    hostname: hostnames.find((h) => h.primary)?.hostname ?? PLATFORM.hostname,
    hostnames,
  });
}

function renderDialog(
  registry: Registry,
  world: Partial<RegistryWorld> = {},
  locale?: string,
) {
  const fn = stubRegistriesApi({ registries: [registry], ...world });
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const onOpenChange = vi.fn();
  const view = renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={admin}>
        <HostnamesDrawer
          registry={registry}
          tenantId="t1"
          tenantName="platform-team"
          open
          onOpenChange={onOpenChange}
        />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true, ...(locale ? { locale } : {}) },
  );
  return { ...view, fn, onOpenChange };
}

const dialog = () =>
  screen.findByRole("dialog", { name: "Hostnames of Docker Hub" });

const isDisabled = (el: HTMLElement) =>
  (el as HTMLButtonElement).disabled ||
  el.getAttribute("aria-disabled") === "true";

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
});

describe("HostnamesDrawer", () => {
  it("lists every hostname with its kind and status, and offers only what applies to each", async () => {
    renderDialog(dockerHub([PRIMARY, PLATFORM, OLD]));
    const d = await dialog();
    const rows = within(
      within(d).getByRole("list", { name: "Hostnames" }),
    ).getAllByRole("listitem");
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringContaining("docker.acme.com"),
      expect.stringContaining("hub.registry.example.com"),
      expect.stringContaining("old.acme.com"),
    ]);

    // The primary: marked, custom, verified; nothing to do with it.
    expect(rows[0]).toHaveTextContent("Primary");
    expect(rows[0]).toHaveTextContent("Custom");
    expect(rows[0]).toHaveTextContent("DNS verified");
    expect(within(rows[0]!).queryByRole("button")).toBeNull();

    // The platform hostname can become the primary but never be released.
    expect(rows[1]).toHaveTextContent("Platform");
    expect(
      within(rows[1]!).getByRole("button", { name: "Make primary" }),
    ).toBeInTheDocument();
    expect(
      within(rows[1]!).queryByRole("button", { name: "Release" }),
    ).toBeNull();

    // A replaced custom hostname can be either.
    expect(
      within(rows[2]!).getByRole("button", { name: "Make primary" }),
    ).toBeInTheDocument();
    expect(
      within(rows[2]!).getByRole("button", { name: "Release" }),
    ).toBeInTheDocument();
  });

  it("says when a hostname's DNS stopped pointing at the registry, and what will happen", async () => {
    renderDialog(
      dockerHub([
        PRIMARY,
        PLATFORM,
        host("old.acme.com", {
          verified_at: AT,
          verify_failing_since: "2026-03-05T10:00:00Z",
        }),
      ]),
    );
    const d = await dialog();
    expect(d).toHaveTextContent("DNS has not pointed at this registry since");
    expect(d).toHaveTextContent("Kurra releases a hostname that keeps failing");
  });

  describe("using another hostname", () => {
    const addField = (d: HTMLElement) =>
      within(d).getByLabelText(/^New hostname/);
    const submit = (d: HTMLElement) =>
      within(d).getByRole("button", { name: "Use this hostname" });

    it("shows the records to add for a name on the organisation's own domain, aimed at the platform hostname", async () => {
      const { user } = renderDialog(
        dockerHub([{ ...PLATFORM, primary: true }]),
      );
      const d = await dialog();
      await user.type(addField(d), "Images.Acme.com");
      expect(
        await within(d).findByText("Add these DNS records first"),
      ).toBeInTheDocument();
      // Text content collapses runs of spaces; the record is one line: name, type, value.
      expect(d).toHaveTextContent(
        "images.acme.com CNAME hub.registry.example.com",
      );
      await waitFor(() =>
        expect(d).toHaveTextContent(
          "_kurra-challenge.images.acme.com TXT kurra-verify=t1token",
        ),
      );
      expect(isDisabled(submit(d))).toBe(false);
    });

    it("shows no record for a name under the base domain, or where the deployment does not verify", async () => {
      const first = renderDialog(dockerHub([{ ...PLATFORM, primary: true }]));
      let d = await dialog();
      await first.user.type(addField(d), "acme.registry.example.com");
      expect(isDisabled(submit(d))).toBe(false);
      expect(screen.queryByText("Add these DNS records first")).toBeNull();
      first.unmount();

      const second = renderDialog(dockerHub([{ ...PLATFORM, primary: true }]), {
        discovery: {
          base_url: "https://kurra.example.com",
          registry_base_domain: "registry.example.com",
          registry_hostname_verify: "off",
          registry_scheme: "https",
          homebrew_metadata: true,
        },
      });
      d = await dialog();
      await second.user.type(addField(d), "images.acme.com");
      expect(isDisabled(submit(d))).toBe(false);
      expect(screen.queryByText("Add these DNS records first")).toBeNull();
    });

    it("holds a name to the hostname rules and keeps the button off", async () => {
      const { user } = renderDialog(
        dockerHub([{ ...PLATFORM, primary: true }]),
      );
      const d = await dialog();
      expect(isDisabled(submit(d))).toBe(true);
      // A field shows its error from the first blur that finds one.
      await user.type(addField(d), "docker");
      await user.tab();
      expect(
        await within(d).findByText(
          /Enter a full hostname, such as docker\.example\.com/,
        ),
      ).toBeInTheDocument();
      expect(isDisabled(submit(d))).toBe(true);
      await user.clear(addField(d));
      await user.type(addField(d), "a.b.registry.example.com");
      await user.tab();
      expect(
        await within(d).findByText(/one name, with no dots in front of it/),
      ).toBeInTheDocument();
      expect(isDisabled(submit(d))).toBe(true);
    });

    it("asks for the new hostname to be typed, then sends it with the confirmation the API wants", async () => {
      const { user, fn } = renderDialog(dockerHub([PRIMARY, PLATFORM]));
      const d = await dialog();
      await user.type(addField(d), "images.acme.com");
      await user.click(submit(d));

      const confirm = await screen.findByRole("alertdialog");
      expect(confirm).toHaveTextContent("Use images.acme.com as the hostname?");
      // The old name keeps serving, the records that name it still point at it, and logins are per name.
      expect(confirm).toHaveTextContent(
        "docker.acme.com keeps working until you release it",
      );
      expect(confirm).toHaveTextContent(".terraform.lock.hcl");
      expect(confirm).toHaveTextContent("docker login and terraform login");
      const go = () =>
        within(confirm).getByRole("button", { name: "Change hostname" });
      expect(isDisabled(go())).toBe(true);

      await user.type(within(confirm).getByRole("textbox"), "images.acme.com");
      await user.click(go());
      await waitFor(() =>
        expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/hub")).toEqual(
          [
            {
              hostname: "images.acme.com",
              confirm_hostname_change: "images.acme.com",
            },
          ],
        ),
      );
      await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
      expect(
        await screen.findByText("images.acme.com is now the hostname."),
      ).toBeInTheDocument();
    });

    it("makes an existing hostname the primary the same way", async () => {
      const { user, fn } = renderDialog(dockerHub([PRIMARY, PLATFORM, OLD]));
      const d = await dialog();
      const row = within(d)
        .getAllByRole("listitem")
        .find((r) => r.textContent?.includes("old.acme.com"))!;
      await user.click(
        within(row).getByRole("button", { name: "Make primary" }),
      );

      const confirm = await screen.findByRole("alertdialog");
      await user.type(within(confirm).getByRole("textbox"), "old.acme.com");
      await user.click(
        within(confirm).getByRole("button", { name: "Change hostname" }),
      );
      await waitFor(() =>
        expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/hub")).toEqual(
          [
            {
              hostname: "old.acme.com",
              confirm_hostname_change: "old.acme.com",
            },
          ],
        ),
      );
    });

    it("shows the server's refusal in the dialog, with its words about the DNS record, and keeps it open", async () => {
      const { user } = renderDialog(dockerHub([PRIMARY, PLATFORM]), {
        hostnameError: () =>
          failure(422, "validation_error", "hostname is not verified", [
            {
              field: "hostname",
              message:
                "is not verified: the name has no CNAME record: add a DNS record images.acme.com CNAME hub.registry.example.com, then retry",
            },
          ]),
      });
      const d = await dialog();
      await user.type(addField(d), "images.acme.com");
      await user.click(submit(d));
      const confirm = await screen.findByRole("alertdialog");
      await user.type(within(confirm).getByRole("textbox"), "images.acme.com");
      await user.click(
        within(confirm).getByRole("button", { name: "Change hostname" }),
      );
      expect(
        await within(confirm).findByText(
          /images\.acme\.com CNAME hub\.registry\.example\.com/,
        ),
      ).toBeInTheDocument();
      expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    });

    it("stops at the registry's limit, naming it, but still lets it switch among the hostnames it holds", async () => {
      renderDialog(dockerHub([PRIMARY, PLATFORM]), {
        entitlements: { max_registry_hostnames: 1 },
      });
      const d = await dialog();
      expect(
        await within(d).findByText(/1 of 1 custom hostnames used/),
      ).toBeInTheDocument();
      expect(d).toHaveTextContent(
        "This registry holds its limit of 1 custom hostname",
      );
      expect(addField(d)).toBeDisabled();
      expect(isDisabled(submit(d))).toBe(true);
      // Making the platform hostname primary adds nothing, so it is still offered.
      expect(
        within(d).getByRole("button", { name: "Make primary" }),
      ).toBeInTheDocument();
    });
  });

  describe("pseudo-locale", () => {
    // Fixture data, not copy: the registry's name and the tenant's.
    const allow = [/^Docker Hub$/, /^platform-team$/];

    it("has no untranslated text in the drawer, its DNS record or its confirmations", async () => {
      const { user } = renderDialog(
        dockerHub([
          PRIMARY,
          PLATFORM,
          host("old.acme.com", {
            verified_at: AT,
            verify_failing_since: "2026-03-05T10:00:00Z",
          }),
        ]),
        { entitlements: { max_registry_hostnames: 5 } },
        "en-XA",
      );
      await screen.findByRole("dialog");
      await screen.findByText(/5/);
      const field = await screen.findByRole("textbox");
      await user.type(field, "images.acme.com");
      await screen.findByText(/CNAME/);
      expect(untranslatedText(document.body, { allow })).toEqual([]);

      // The last row is the replaced custom hostname, whose last button is Release, in whatever words the locale has.
      const rows = screen.getAllByRole("listitem");
      const release = within(rows[rows.length - 1]!)
        .getAllByRole("button")
        .at(-1)!;
      await user.click(release);
      await screen.findByRole("alertdialog");
      expect(untranslatedText(document.body, { allow })).toEqual([]);
    });
  });

  describe("releasing a hostname", () => {
    it("asks for the name, says what stops and who may take it, then releases with the confirmation", async () => {
      const { user, fn } = renderDialog(dockerHub([PRIMARY, PLATFORM, OLD]));
      const d = await dialog();
      await user.click(within(d).getByRole("button", { name: "Release" }));

      const confirm = await screen.findByRole("alertdialog");
      expect(confirm).toHaveTextContent("Release old.acme.com?");
      expect(confirm).toHaveTextContent(
        "Clients still using it fail to connect",
      );
      // Outside the base domain, anyone who can prove the name may take it.
      expect(confirm).toHaveTextContent(
        "Anyone who can prove the name is theirs",
      );
      const go = () =>
        within(confirm).getByRole("button", { name: "Release hostname" });
      expect(isDisabled(go())).toBe(true);

      await user.type(within(confirm).getByRole("textbox"), "old.acme.com");
      await user.click(go());
      await waitFor(() =>
        expect(
          fn.mock.calls.some(
            ([url, init]) =>
              String(url) ===
                "/api/v1/tenants/t1/registry-hostnames/old.acme.com?confirm=old.acme.com" &&
              (init as RequestInit | undefined)?.method === "DELETE",
          ),
        ).toBe(true),
      );
      expect(
        await screen.findByText("old.acme.com was released."),
      ).toBeInTheDocument();
    });

    it("says a name under the base domain stays reserved for the tenant", async () => {
      const { user } = renderDialog(
        dockerHub([PRIMARY, PLATFORM, host("acme.registry.example.com")]),
      );
      const d = await dialog();
      await user.click(within(d).getByRole("button", { name: "Release" }));
      const confirm = await screen.findByRole("alertdialog");
      expect(confirm).toHaveTextContent(
        "Names under registry.example.com stay reserved for this tenant",
      );
      expect(confirm).not.toHaveTextContent("Anyone who can prove");
    });
  });
});
