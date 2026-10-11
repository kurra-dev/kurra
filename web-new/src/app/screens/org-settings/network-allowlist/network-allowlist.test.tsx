import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../../lib/auth";
import type { Me } from "../../../lib/types";
import type { AllowlistEntry } from "../../../lib/types-network-allowlist";
import { OrgSettings } from "../org-settings";
import { NetworkAllowlist } from "./network-allowlist";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const failure = (
  status: number,
  code: string,
  message: string,
  details?: { field: string; message: string }[],
) => json({ error: { code, message, details } }, status);

const READ = [
  "org_settings:read",
  "entitlements:read",
  "network_allowlist:read",
];
const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [...READ, "network_allowlist:write"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};
const auditor: Me = { ...owner, permissions: READ };

const entry = (over: Partial<AllowlistEntry> = {}): AllowlistEntry => ({
  id: "e1",
  organization_id: "o1",
  prefix: "10.20.0.0/16",
  description: "Internal Artifactory",
  created_by: "u9",
  created_by_name: "Ada Lovelace",
  created_at: "2026-03-14T10:00:00Z",
  ...over,
});

interface World {
  entries: AllowlistEntry[];
  limit: number;
  /** Answers POST with this instead of adding. */
  postFailure?: () => Response;
  deleteFailure?: () => Response;
  listFailure?: boolean;
  plan: Record<string, unknown>;
}

function newWorld(over: Partial<World> = {}): World {
  return {
    entries: [
      entry(),
      entry({
        id: "e2",
        prefix: "registry.corp.example",
        description: "",
        created_by: "",
        created_by_name: "",
      }),
    ],
    limit: 100,
    plan: {},
    ...over,
  };
}

function stub(world: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const p = new URL(input, "http://x").pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({
        max_upstreams: 0,
        edition: "enterprise",
        private_network_allowlist: true,
        ...world.plan,
      });
    if (p === "/api/v1/organizations/o1/network-allowlist") {
      if (method === "POST") {
        if (world.postFailure) return world.postFailure();
        const body = JSON.parse(String(init?.body)) as {
          prefix: string;
          description?: string;
        };
        const created = entry({
          id: `e${world.entries.length + 1}`,
          prefix: body.prefix,
          description: body.description ?? "",
        });
        world.entries = [...world.entries, created];
        return json(created, 201);
      }
      if (world.listFailure)
        return failure(400, "bad_request", "The server said no");
      return json({
        data: world.entries,
        meta: { total: world.entries.length, limit: world.limit },
      });
    }
    const one = /^\/api\/v1\/organizations\/o1\/network-allowlist\/(.+)$/.exec(
      p,
    );
    if (one && method === "DELETE") {
      if (world.deleteFailure) return world.deleteFailure();
      world.entries = world.entries.filter((e) => e.id !== one[1]);
      return new Response(null, { status: 204 });
    }
    if (p === "/api/v1/organizations/o1/settings") return json({});
    if (p === "/api/v1/organizations/o1")
      return json({
        id: "o1",
        name: "Acme",
        max_tenants: 0,
        max_members: 0,
        created_at: "2026-03-14T10:00:00Z",
      });
    return failure(404, "not_found", "no");
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const calls = (fn: ReturnType<typeof stub>, method: string, path: RegExp) =>
  fn.mock.calls.filter(
    ([url, init]) =>
      path.test(new URL(String(url), "http://x").pathname) &&
      ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );
const bodyOf = (call: unknown[] | undefined) =>
  JSON.parse(String((call?.[1] as RequestInit).body));

function renderSection(who: Me = owner) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <NetworkAllowlist
          sectionId="network-allowlist"
          onDirtyChange={() => {}}
          search={{}}
          onSearchChange={() => {}}
        />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

function renderPage(who: Me = owner) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <OrgSettings />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
      takeRecords() {
        return [];
      }
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

const table = () => screen.findByRole("table", { name: "Network allowlist" });
type User = ReturnType<typeof renderSection>["user"];

async function openAdd(user: User) {
  await user.click(await screen.findByRole("button", { name: "Add entry" }));
  return screen.findByRole("dialog", { name: "Add to the allowlist" });
}
const prefixField = (dialog: HTMLElement) =>
  within(dialog).getByRole("textbox", { name: /^Range or hostname/ });
const submit = (user: User, dialog: HTMLElement) =>
  user.click(within(dialog).getByRole("button", { name: "Add to allowlist" }));

describe("Network allowlist: list", () => {
  it("lists each entry's range, description, who added it and when, with the count", async () => {
    stub(newWorld());
    renderSection();
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(2),
    );
    const first = within(t).getByText("10.20.0.0/16").closest("[role=row]");
    expect(first).toHaveTextContent("Internal Artifactory");
    expect(first).toHaveTextContent("Ada Lovelace");
    expect(within(first as HTMLElement).getByRole("time")).toHaveAttribute(
      "datetime",
      "2026-03-14T10:00:00Z",
    );
    const second = within(t)
      .getByText("registry.corp.example")
      .closest("[role=row]");
    expect(second).toHaveTextContent("Not recorded");
    expect(screen.getByText("2 of 100 entries")).toBeInTheDocument();
    expect(
      screen.getByText(/Keep each as narrow as you can/),
    ).toBeInTheDocument();
  });

  it("lets every column sort from its header", async () => {
    stub(newWorld());
    renderSection();
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(2),
    );
    expectEveryColumnSortable(t);
  });

  it("sorts by the range header and reverses on a second click", async () => {
    stub(newWorld());
    const { user } = renderSection();
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(2),
    );
    const order = () =>
      within(t)
        .getAllByRole("row")
        .slice(1)
        .map(
          (r) =>
            /10\.20\.0\.0\/16|registry\.corp\.example/.exec(
              r.textContent ?? "",
            )?.[0],
        );
    const header = within(t).getByRole("button", {
      name: /^Range or hostname/,
    });
    await user.click(header);
    expect(order()).toEqual(["10.20.0.0/16", "registry.corp.example"]);
    await user.click(header);
    expect(order()).toEqual(["registry.corp.example", "10.20.0.0/16"]);
  });

  it("explains the allowlist and the risk of a broad range when it is empty", async () => {
    stub(newWorld({ entries: [] }));
    renderSection();
    expect(
      await screen.findByText("No private addresses are allowed"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /lets every tenant of the organization reach everything inside it/,
      ),
    ).toBeInTheDocument();
  });

  it("is read-only with network_allowlist:read alone, and says why", async () => {
    const fn = stub(newWorld());
    const { user } = renderSection(auditor);
    const add = await screen.findByRole("button", { name: "Add entry" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    await user.click(add);
    expect(screen.queryByRole("dialog")).toBeNull();
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(2),
    );
    await user.click(
      within(t).getByRole("button", { name: "Actions for 10.20.0.0/16" }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Remove" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(calls(fn, "DELETE", /network-allowlist/)).toHaveLength(0);
  });

  it("makes Add unavailable at the limit", async () => {
    stub(newWorld({ limit: 2 }));
    renderSection();
    expect(await screen.findByText("2 of 2 entries")).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Add entry" })).toHaveAttribute(
        "aria-disabled",
        "true",
      ),
    );
  });

  it("shows a failed load with the reason and loads again on Try again", async () => {
    const world = newWorld({ listFailure: true });
    stub(world);
    const { user } = renderSection();
    expect(
      await screen.findByText("Couldn't load the allowlist."),
    ).toBeInTheDocument();
    world.listFailure = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await table()).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stub(newWorld());
    const { container } = renderSection();
    await waitFor(async () =>
      expect(within(await table()).getAllByRole("row").length).toBeGreaterThan(
        2,
      ),
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Network allowlist: add", () => {
  it("checks the range before asking, shows how it will be stored, and posts the canonical text", async () => {
    const world = newWorld({ entries: [] });
    const fn = stub(world);
    const { user } = renderSection();
    const dialog = await openAdd(user);
    expect(dialog).toHaveTextContent(
      /Every tenant of the organization will be able to reach/,
    );
    await user.type(prefixField(dialog), "10.20.5.1");
    expect(dialog).toHaveTextContent("Saved as 10.20.5.1/32");
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Description/ }),
      "  Build cache  ",
    );
    await submit(user, dialog);
    await waitFor(() =>
      expect(calls(fn, "POST", /network-allowlist$/)).toHaveLength(1),
    );
    expect(bodyOf(calls(fn, "POST", /network-allowlist$/)[0])).toEqual({
      prefix: "10.20.5.1",
      description: "Build cache",
    });
    expect(
      await screen.findByText("Added 10.20.5.1 to the allowlist"),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it.each([
    ["", "Enter a range or a hostname."],
    ["0.0.0.0/0", "This range includes public addresses."],
    ["8.8.8.0/24", "This range includes public addresses."],
    ["169.254.0.0/16", "includes a cloud metadata address"],
    ["10.0.0.0/33", "Enter a range such as 10.20.0.0/16"],
    ["localhost", "This address or name can't be allowed."],
    ["127.0.0.1", "This address or name can't be allowed."],
  ])(
    "refuses %j on the field without calling the server",
    async (typed, problem) => {
      const fn = stub(newWorld({ entries: [] }));
      const { user } = renderSection();
      const dialog = await openAdd(user);
      if (typed) await user.type(prefixField(dialog), typed);
      await submit(user, dialog);
      expect(
        await within(dialog).findByText(new RegExp(problem)),
      ).toBeInTheDocument();
      expect(prefixField(dialog)).toHaveAttribute("aria-invalid", "true");
      expect(calls(fn, "POST", /network-allowlist$/)).toHaveLength(0);
    },
  );

  it("catches a duplicate in another spelling before asking", async () => {
    const fn = stub(newWorld());
    const { user } = renderSection();
    const dialog = await openAdd(user);
    await user.type(prefixField(dialog), "10.20.7.9/16");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText("This is already on the allowlist."),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", /network-allowlist$/)).toHaveLength(0);
  });

  it("refuses a description over 200 characters on its field", async () => {
    const fn = stub(newWorld({ entries: [] }));
    const { user } = renderSection();
    const dialog = await openAdd(user);
    await user.type(prefixField(dialog), "10.1.0.0/16");
    await user.click(
      within(dialog).getByRole("textbox", { name: /^Description/ }),
    );
    await user.paste("x".repeat(201));
    await submit(user, dialog);
    expect(
      await within(dialog).findByText("Use at most 200 characters."),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", /network-allowlist$/)).toHaveLength(0);
  });

  it("puts a server 422 and a server 409 on the prefix field and keeps what was typed", async () => {
    const world = newWorld({
      entries: [],
      postFailure: () =>
        failure(422, "validation_error", "bad", [
          { field: "prefix", message: "the server does not like this prefix" },
        ]),
    });
    stub(world);
    const { user } = renderSection();
    const dialog = await openAdd(user);
    await user.type(prefixField(dialog), "10.1.0.0/16");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/the server does not like this prefix/),
    ).toBeInTheDocument();
    expect(prefixField(dialog)).toHaveValue("10.1.0.0/16");

    world.postFailure = () =>
      failure(409, "conflict", "taken", [
        { field: "prefix", message: "this prefix is already allowlisted" },
      ]);
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/this prefix is already allowlisted/),
    ).toBeInTheDocument();
  });

  it("says so when the server refuses for the plan or for the limit", async () => {
    const world = newWorld({
      entries: [],
      postFailure: () => failure(403, "forbidden", "not licensed"),
    });
    stub(world);
    const { user } = renderSection();
    const dialog = await openAdd(user);
    await user.type(prefixField(dialog), "10.1.0.0/16");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(
        /Your plan doesn't include the network allowlist\./,
      ),
    ).toBeInTheDocument();
    world.postFailure = () => failure(403, "quota_exceeded", "full");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(
        /The allowlist is full\. Remove an entry first\./,
      ),
    ).toBeInTheDocument();
  });
});

describe("Network allowlist: remove", () => {
  async function openRemove(user: User, prefix: string) {
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(2),
    );
    await user.click(
      within(t).getByRole("button", { name: `Actions for ${prefix}` }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Remove" }));
    return screen.findByRole("alertdialog", {
      name: `Remove ${prefix} from the allowlist?`,
    });
  }

  it("states the effect, removes the entry and says so", async () => {
    const world = newWorld();
    const fn = stub(world);
    const { user } = renderSection();
    const dialog = await openRemove(user, "10.20.0.0/16");
    expect(dialog).toHaveTextContent(
      /Private addresses matching 10\.20\.0\.0\/16 stop being allowed/,
    );
    expect(dialog).toHaveTextContent(/stops fetching until you allow it again/);
    expect(dialog).toHaveTextContent(/New mirrors can't be pointed at it/);
    expect(dialog).toHaveTextContent(/Recorded in the audit log/);
    await user.click(
      within(dialog).getByRole("button", { name: "Remove entry" }),
    );
    await waitFor(() =>
      expect(calls(fn, "DELETE", /network-allowlist\/e1$/)).toHaveLength(1),
    );
    expect(
      await screen.findByText("Removed 10.20.0.0/16 from the allowlist"),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(
        within(
          screen.getByRole("table", { name: "Network allowlist" }),
        ).queryByText("10.20.0.0/16"),
      ).toBeNull(),
    );
  });

  it("shows a failure in the dialog and keeps the entry; a 404 reads as already removed", async () => {
    const world = newWorld({
      deleteFailure: () => failure(500, "internal_error", "boom"),
    });
    stub(world);
    const { user } = renderSection();
    const dialog = await openRemove(user, "10.20.0.0/16");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove entry" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't remove 10\.20\.0\.0\/16\./),
    ).toBeInTheDocument();
    world.deleteFailure = () => failure(404, "not_found", "entry not found");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove entry" }),
    );
    expect(
      await within(dialog).findByText(/It was already removed\./),
    ).toBeInTheDocument();
  });
});

describe("Network allowlist: on the settings page", () => {
  it("is a section with its own heading for a person with network_allowlist:read", async () => {
    stub(newWorld());
    renderPage();
    expect(
      await screen.findByRole("heading", {
        level: 2,
        name: "Network allowlist",
      }),
    ).toBeInTheDocument();
    expect(await table()).toBeInTheDocument();
  });

  it("is left out without network_allowlist:read and requests nothing", async () => {
    const fn = stub(newWorld());
    renderPage({
      ...owner,
      permissions: ["org_settings:read", "entitlements:read"],
    });
    await screen.findByRole("heading", {
      level: 1,
      name: "Organization settings",
    });
    await screen
      .findByRole("heading", { level: 2, name: "Operational limits" })
      .catch(() => null);
    expect(
      screen.queryByRole("heading", { name: "Network allowlist" }),
    ).toBeNull();
    expect(calls(fn, "GET", /network-allowlist/)).toHaveLength(0);
  });

  it("stays as a locked state when the plan lacks it, without requesting the list", async () => {
    const fn = stub(newWorld({ plan: { private_network_allowlist: false } }));
    renderPage();
    expect(
      await screen.findByRole("heading", {
        level: 2,
        name: "Network allowlist",
      }),
    ).toBeInTheDocument();
    expect(
      await screen.findByText(
        /Network allowlist is part of the Enterprise plan|Contact sales/,
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("table", { name: "Network allowlist" }),
    ).toBeNull();
    expect(calls(fn, "GET", /network-allowlist/)).toHaveLength(0);
  });

  it.each([
    ["saas", "kurra's hosted service"],
    ["oss", "the open-source edition"],
  ])("shows only the edition note on %s", async (edition, name) => {
    const fn = stub(
      newWorld({ plan: { edition, private_network_allowlist: false } }),
    );
    renderPage();
    expect(
      await screen.findByText(`Network allowlist isn't available on ${name}.`),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { name: "Network allowlist" }),
    ).toBeNull();
    expect(calls(fn, "GET", /network-allowlist/)).toHaveLength(0);
  });
});
