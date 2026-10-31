import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import {
  AT,
  calls,
  failure,
  reg,
  stubRegistriesApi,
  urls,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { Credentials } from "./credentials";
import type { CredentialsSearch } from "./credentials-state";

const SECRET = "s3cr3t-Value-0123456789";
const SECRET2 = "n3w-Rotated-Value-98765";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["credentials:read", "credentials:write", "registries:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = {
  ...admin,
  permissions: ["credentials:read", "registries:read"],
};
const blind: Me = {
  ...admin,
  permissions: ["credentials:read", "credentials:write"],
};
const nobody: Me = { ...admin, permissions: ["registries:read"] };

const CREDS = [
  {
    id: "cr1",
    tenant_id: "t1",
    name: "hub-login",
    description: "Docker Hub pulls",
    scheme: "basic" as const,
    username: "ci-bot",
    created_at: AT,
    updated_at: "2026-03-05T10:00:00Z",
  },
  {
    id: "cr2",
    tenant_id: "t1",
    name: "ghcr-token",
    scheme: "bearer" as const,
    created_at: AT,
    updated_at: AT,
  },
  {
    id: "cr3",
    tenant_id: "t1",
    name: "cargo-key",
    scheme: "raw" as const,
    created_at: AT,
    updated_at: AT,
  },
];

const registries = () => [
  reg({
    id: "hub",
    ecosystem: "docker",
    display_name: "Docker Hub",
    slug: "hub",
    upstream_url: "https://registry-1.docker.io",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "corp",
    display_name: "Corp npm",
    slug: "corp",
    upstream_url: "https://npm.corp.example",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "extra",
    ecosystem: "pypi",
    display_name: "Extra index",
    slug: "extra",
    upstream_url: "https://pypi.corp.example",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "deb",
    ecosystem: "apt",
    display_name: "Debian",
    slug: "debian",
    upstream_url: "https://deb.debian.org/debian",
  }),
  reg({
    id: "old",
    ecosystem: "pypi",
    display_name: "Old index",
    slug: "old-index",
    upstream_url: "https://pypi.example.com",
    upstream_credential_id: "cr2",
    state: "removed",
    deleted_at: new Date(Date.now() - 2 * 86_400_000).toISOString(),
  }),
];

const world = (over: Partial<RegistryWorld> = {}): RegistryWorld => ({
  registries: registries(),
  credentials: CREDS.map((c) => ({ ...c })),
  ...over,
});

interface Spies {
  search?: (s: CredentialsSearch) => void;
}

function Harness({
  me,
  start,
  spies,
}: {
  me: Me;
  start: CredentialsSearch;
  spies: Spies;
}) {
  const [search, setSearch] = useState<CredentialsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Credentials
        search={search}
        mirrorsPath="/dashboard/registry/mirrors"
        onSearchChange={(patch) =>
          setSearch((prev) => {
            const next = { ...prev, ...patch };
            spies.search?.(next);
            return next;
          })
        }
      />
    </AuthProvider>
  );
}

function renderPage(
  me: Me = admin,
  start: CredentialsSearch = {},
  spies: Spies = {},
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness me={me} start={start} spies={spies} />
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

const table = () =>
  screen.findByRole("table", { name: "Upstream credentials" });
const rowOf = (t: HTMLElement, name: string) =>
  within(t)
    .getByText(name, { selector: "a" })
    .closest("[role=row]") as HTMLElement;
const rowNames = async () => {
  const t = await table();
  return within(t)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getByRole("rowheader").textContent ?? "");
};
type User = ReturnType<typeof renderPage>["user"];

const openMenu = async (user: User, name: string, item: string) => {
  const t = await table();
  await waitFor(() =>
    expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
  );
  await user.click(
    within(rowOf(t, name)).getByRole("button", { name: `Actions for ${name}` }),
  );
  await user.click(await screen.findByRole("menuitem", { name: item }));
};

/** No trace of a secret anywhere the person or a screen reader could reach. */
const expectNoSecret = (...secrets: string[]) => {
  for (const s of secrets) {
    expect(document.documentElement.innerHTML).not.toContain(s);
    expect(document.title).not.toContain(s);
  }
};

describe("Credentials: list", () => {
  it("lists every credential by name with how it signs in and which mirrors use it", async () => {
    stubRegistriesApi(world());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(await rowNames()).toEqual(["cargo-key", "ghcr-token", "hub-login"]);
    const hub = rowOf(t, "hub-login");
    expect(hub).toHaveTextContent("Basic");
    expect(hub).toHaveTextContent("ci-bot");
    await waitFor(() => expect(hub).toHaveTextContent("Docker Hub"));
    // Two links and the rest behind "+1 more".
    expect(hub).toHaveTextContent("Corp npm");
    expect(hub).toHaveTextContent("+1 more");
    expect(
      within(hub).getByRole("link", { name: "Docker Hub" }),
    ).toHaveAttribute("href", "/dashboard/registry/mirrors?mirror=hub");
    // A removed mirror still counts (the server refuses the delete); it is named by a short id, and its link shows its state.
    const ghcr = rowOf(t, "ghcr-token");
    expect(
      within(ghcr).getByRole("link", { name: "Mirror old, removed" }),
    ).toHaveAttribute(
      "href",
      "/dashboard/registry/mirrors?mirror=old&state=removed",
    );
    expect(rowOf(t, "cargo-key")).toHaveTextContent("Not used");
    expect(rowOf(t, "cargo-key")).toHaveTextContent("Raw");
    expect(hub.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(document.title).toBe("Upstream credentials | Kurra");
  });

  it("has one bounded, self-scrolling ledger", async () => {
    stubRegistriesApi(world());
    renderPage();
    await table();
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]'),
    ).toHaveLength(1);
  });

  it("has no axe violations", async () => {
    stubRegistriesApi(world());
    const { container } = renderPage();
    await table();
    await waitFor(() =>
      expect(screen.getByText("hub-login")).toBeInTheDocument(),
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Credentials: search and filters", () => {
  it("searches name, username and the mirror using it; the URL follows and clears", async () => {
    stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    await table();
    await screen.findByText("Docker Hub");
    const box = screen.getByRole("searchbox", {
      name: "Search upstream credentials",
    });
    await user.type(box, "ci-bot");
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "ci-bot" }),
      ),
    );
    await waitFor(async () => expect(await rowNames()).toEqual(["hub-login"]));
    await user.clear(box);
    await user.type(box, "extra index");
    const chip = await screen.findByRole("button", {
      name: /Search: extra index/,
    });
    await waitFor(async () => expect(await rowNames()).toEqual(["hub-login"]));
    await user.click(chip);
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
  });

  it("filters by scheme and by use from the URL", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { scheme: "bearer,raw" });
    await waitFor(async () =>
      expect(await rowNames()).toEqual(["cargo-key", "ghcr-token"]),
    );
    first.unmount();
    renderPage(admin, { use: "unused" });
    await waitFor(async () => expect(await rowNames()).toEqual(["cargo-key"]));
    expect(
      screen.getByRole("button", { name: /Mirror use: Not used/ }),
    ).toBeInTheDocument();
  });

  it("says nothing matches when the search finds nothing", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { q: "zzz" });
    expect(
      await screen.findByText("No matching upstream credentials"),
    ).toBeInTheDocument();
  });

  it("sorts by how many mirrors use it", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { sort: "used", dir: "desc" });
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "hub-login",
        "ghcr-token",
        "cargo-key",
      ]),
    );
  });

  it("can be sorted by every column", async () => {
    stubRegistriesApi(world());
    renderPage();
    const t = await table();
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
    expectEveryColumnSortable(t);
  });

  it("sorts by the type from its header, then reverses", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
    const header = within(await table()).getByRole("button", { name: "Type" });
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "hub-login",
        "ghcr-token",
        "cargo-key",
      ]),
    );
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "cargo-key",
        "ghcr-token",
        "hub-login",
      ]),
    );
  });

  it("keeps the credentials with no username last either way", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
    const header = within(await table()).getByRole("button", {
      name: "Username",
    });
    await user.click(header);
    await waitFor(async () => expect((await rowNames())[0]).toBe("hub-login"));
    await user.click(header);
    await waitFor(async () => expect((await rowNames())[0]).toBe("hub-login"));
  });
});

describe("Credentials: states", () => {
  it("shows the first-run empty state with an Add action", async () => {
    stubRegistriesApi(world({ credentials: [], registries: [] }));
    renderPage();
    expect(
      await screen.findByText("No upstream credentials yet"),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Add upstream credential" }).length,
    ).toBeGreaterThan(0);
  });

  it("says no permission without credentials:read and fetches nothing", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(nobody);
    expect(
      await screen.findByText("You can't view upstream credentials"),
    ).toBeInTheDocument();
    expect(urls(fn).some((u) => u.includes("upstream-credentials"))).toBe(
      false,
    );
  });

  it("says no permission when the server answers 403", async () => {
    stubRegistriesApi(world({ credsStatus: 403 }));
    renderPage();
    expect(
      await screen.findByText("You can't view upstream credentials"),
    ).toBeInTheDocument();
  });

  it("shows an error with retry when the list fails", async () => {
    stubRegistriesApi(world({ credsStatus: 500 }));
    renderPage();
    expect(
      await screen.findByText("Couldn't load upstream credentials", undefined, {
        timeout: 5000,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("makes Add, Edit, Rotate and Delete unavailable, with the reason, without credentials:write", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(viewer);
    await screen.findByText("hub-login");
    const add = screen.getByRole("button", { name: "Add upstream credential" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    await user.click(add);
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(
      screen.getByRole("button", { name: "Actions for cargo-key" }),
    );
    for (const item of [
      "Edit upstream credential",
      "Rotate secret",
      "Delete upstream credential",
    ])
      expect(
        await screen.findByRole("menuitem", { name: item }),
      ).toHaveAttribute("aria-disabled", "true");
  });

  it("tells a stale link its credential no longer exists", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { credential: "gone" });
    expect(
      await screen.findByText("Upstream credential not found"),
    ).toBeInTheDocument();
  });
});

describe("Credentials: detail drawer", () => {
  it("shows the facts, the mirrors using it, and never a secret or a field for one", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await user.click(within(t).getByText("hub-login", { selector: "a" }));
    const drawer = await screen.findByRole("dialog", { name: "hub-login" });
    expect(drawer).toHaveTextContent("Basic");
    expect(drawer).toHaveTextContent("ci-bot");
    expect(drawer).toHaveTextContent("Docker Hub pulls");
    expect(drawer).toHaveTextContent("write-only");
    await waitFor(() => expect(drawer).toHaveTextContent("Extra index"));
    expect(
      within(drawer).getByRole("link", { name: "Corp npm" }),
    ).toHaveAttribute("href", "/dashboard/registry/mirrors?mirror=corp");
    expect(drawer.querySelector("input")).toBeNull();
    expect(drawer.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(
      within(drawer).getByRole("button", { name: "Rotate secret" }),
    ).toBeInTheDocument();
  });

  it("says an unused credential is safe to delete", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { credential: "cr3" });
    const drawer = await screen.findByRole("dialog", { name: "cargo-key" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent(
        "No mirror uses this upstream credential",
      ),
    );
  });
});

describe("Credentials: add", () => {
  const openAdd = async (user: User) => {
    await screen.findByText("hub-login");
    await user.click(
      screen.getByRole("button", { name: "Add upstream credential" }),
    );
    return screen.findByRole("dialog", { name: "Add upstream credential" });
  };
  const submit = (user: User, dialog: HTMLElement) =>
    user.click(
      within(dialog).getByRole("button", { name: "Add upstream credential" }),
    );
  const secretBox = (dialog: HTMLElement) =>
    dialog.querySelector('input[name="secret"]') as HTMLInputElement;
  const UPSTREAM = "https://registry.example.com";
  const typeUpstreams = (user: User, dialog: HTMLElement, value = UPSTREAM) =>
    user.type(within(dialog).getByLabelText(/^Allowed upstreams/), value);

  it("creates a bearer credential, sends the secret once, then leaves no trace of it", async () => {
    const fn = stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    const dialog = await openAdd(user);
    expect(secretBox(dialog)).toHaveAttribute("type", "password");
    expect(secretBox(dialog)).toHaveAttribute("autocomplete", "off");
    await user.type(within(dialog).getByLabelText(/^Name/), "  npm-ci  ");
    await user.type(within(dialog).getByLabelText(/^Description/), "CI token");
    await typeUpstreams(user, dialog, `  ${UPSTREAM}  \n\n${UPSTREAM}/npm`);
    await user.click(secretBox(dialog));
    await user.paste(SECRET);
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials"),
      ).toEqual([
        {
          name: "npm-ci",
          description: "CI token",
          scheme: "bearer",
          secret: SECRET,
          allowed_upstreams: [UPSTREAM, `${UPSTREAM}/npm`],
        },
      ]),
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ credential: "cr-new", new: undefined }),
      ),
    );
    expect(
      await screen.findByText("Upstream credential npm-ci added"),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("dialog", { name: "npm-ci" }),
    ).toBeInTheDocument();
    expectNoSecret(SECRET);
    // Not in the URL state either.
    expect(JSON.stringify(spy.mock.calls)).not.toContain(SECRET);
  });

  it("asks for a username only for Basic, and sends it", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openAdd(user);
    expect(within(dialog).queryByLabelText(/^Username/)).toBeNull();
    await user.type(within(dialog).getByLabelText(/^Name/), "pypi-basic");
    await user.click(within(dialog).getByRole("combobox", { name: /^Type/ }));
    await user.click(await screen.findByRole("option", { name: "Basic" }));
    await user.type(within(dialog).getByLabelText(/^Username/), "svc");
    await typeUpstreams(user, dialog);
    await user.click(secretBox(dialog));
    await user.paste(SECRET);
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials")[0],
      ).toEqual({
        name: "pypi-basic",
        scheme: "basic",
        username: "svc",
        secret: SECRET,
        allowed_upstreams: [UPSTREAM],
      }),
    );
  });

  it("asks for at least one plain http(s) upstream, and says so before sending", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.type(within(dialog).getByLabelText(/^Name/), "needs-upstream");
    await user.click(secretBox(dialog));
    await user.paste(SECRET);
    await submit(user, dialog);
    expect(
      await within(dialog).findAllByText("Enter at least one upstream URL."),
    ).not.toHaveLength(0);

    await typeUpstreams(user, dialog, "https://u:p@registry.example.com");
    await submit(user, dialog);
    expect(
      await within(dialog).findAllByText(
        "Each line must be an http or https URL without a username, query or fragment.",
      ),
    ).not.toHaveLength(0);
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials"),
    ).toEqual([]);
  });

  it("validates before sending, without echoing the secret", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await submit(user, dialog);
    expect(
      await within(dialog).findAllByText("Enter a name."),
    ).not.toHaveLength(0);
    expect(within(dialog).getAllByText("Enter the secret.")).not.toHaveLength(
      0,
    );
    await user.click(within(dialog).getByRole("combobox", { name: /^Type/ }));
    await user.click(await screen.findByRole("option", { name: "Basic" }));
    await user.type(within(dialog).getByLabelText(/^Name/), "x");
    await user.click(secretBox(dialog));
    await user.paste("a".repeat(8193));
    await submit(user, dialog);
    expect(
      await within(dialog).findAllByText(
        "Enter a username. The Basic type needs one.",
      ),
    ).not.toHaveLength(0);
    expect(
      within(dialog).getAllByText(/Use 8,192 characters or fewer/).length,
    ).toBeGreaterThan(0);
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials"),
    ).toEqual([]);
  });

  it("puts a taken name on its field and keeps the dialog open", async () => {
    stubRegistriesApi(
      world({
        credPostError: () =>
          failure(
            409,
            "conflict",
            "an upstream credential with this name already exists",
            [{ field: "name", message: "already in use" }],
          ),
      }),
    );
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.type(within(dialog).getByLabelText(/^Name/), "hub-login");
    await typeUpstreams(user, dialog);
    await user.click(secretBox(dialog));
    await user.paste(SECRET);
    await submit(user, dialog);
    expect(
      await within(dialog).findAllByText(
        "An upstream credential with this name already exists. Choose another name.",
      ),
    ).not.toHaveLength(0);
    expect(
      screen.getByRole("dialog", { name: "Add upstream credential" }),
    ).toBeInTheDocument();
  });

  it("shows a server 422 on the secret in our words, never the server's", async () => {
    stubRegistriesApi(
      world({
        credPostError: () =>
          failure(
            422,
            "validation_error",
            "secret must be at most 8192 characters",
            [{ field: "secret", message: "must be at most 8192 characters" }],
          ),
      }),
    );
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.type(within(dialog).getByLabelText(/^Name/), "big");
    await typeUpstreams(user, dialog);
    await user.click(secretBox(dialog));
    await user.paste(SECRET);
    await submit(user, dialog);
    expect(
      await within(dialog).findAllByText("Use 8,192 characters or fewer."),
    ).not.toHaveLength(0);
  });
});

describe("Credentials: add with an upstream rate limit", () => {
  it("sends the limit with the new credential", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await screen.findByText("hub-login");
    await user.click(
      screen.getByRole("button", { name: "Add upstream credential" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Add upstream credential",
    });
    await user.type(within(dialog).getByLabelText(/^Name/), "npm-ci");
    await user.type(
      within(dialog).getByLabelText(/^Allowed upstreams/),
      "https://registry.example.com",
    );
    await user.click(
      dialog.querySelector('input[name="secret"]') as HTMLInputElement,
    );
    await user.paste(SECRET);
    await user.type(within(dialog).getByLabelText(/^Upstream rate limit/), "8");
    await user.type(within(dialog).getByLabelText(/^Upstream burst/), "16");
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream credential" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials"),
      ).toEqual([
        {
          name: "npm-ci",
          scheme: "bearer",
          secret: SECRET,
          allowed_upstreams: ["https://registry.example.com"],
          upstream_rate_limit: { requests_per_second: 8, burst: 16 },
        },
      ]),
    );
  });
});

describe("Credentials: edit", () => {
  it("changes only what changed", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await openMenu(user, "ghcr-token", "Edit upstream credential");
    const dialog = await screen.findByRole("dialog", {
      name: "Edit ghcr-token",
    });
    // The secret is only for adding or changing an allowed upstream: masked, empty, and not sent unless typed.
    const optionalSecret = dialog.querySelector('input[name="secret"]');
    expect(optionalSecret).toHaveAttribute("type", "password");
    expect(optionalSecret).toHaveValue("");
    const save = within(dialog).getByRole("button", { name: "Save changes" });
    expect(save).toHaveAttribute("aria-disabled", "true");
    const name = within(dialog).getByLabelText(/^Name/);
    await user.clear(name);
    await user.type(name, "ghcr-prod");
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr2"),
      ).toEqual([{ name: "ghcr-prod" }]),
    );
    expect(await screen.findByText("ghcr-prod saved")).toBeInTheDocument();
  });

  it("sends the allowed upstreams when they changed, with the secret when one is typed", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "cr2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Edit ghcr-token",
    });
    const upstreams = within(dialog).getByLabelText(/^Allowed upstreams/);
    expect(upstreams).toHaveValue("https://registry.example.com");
    await user.clear(upstreams);
    await user.type(upstreams, "https://ghcr.example.com/v2");
    await user.click(dialog.querySelector('input[name="secret"]')!);
    await user.paste(SECRET);
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr2"),
      ).toEqual([
        { allowed_upstreams: ["https://ghcr.example.com/v2"], secret: SECRET },
      ]),
    );
  });

  it("switching to Basic needs a username, and switching away clears it", async () => {
    const fn = stubRegistriesApi(world());
    const first = renderPage(admin, { edit: "cr2" });
    let dialog = await screen.findByRole("dialog", { name: "Edit ghcr-token" });
    await first.user.click(
      within(dialog).getByRole("combobox", { name: /^Type/ }),
    );
    await first.user.click(
      await screen.findByRole("option", { name: "Basic" }),
    );
    await first.user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(
      await within(dialog).findAllByText(
        "Enter a username. The Basic type needs one.",
      ),
    ).not.toHaveLength(0);
    await first.user.type(within(dialog).getByLabelText(/^Username/), "robot");
    await first.user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr2"),
      ).toEqual([{ scheme: "basic", username: "robot" }]),
    );
    first.unmount();

    const { user } = renderPage(admin, { edit: "cr1" });
    dialog = await screen.findByRole("dialog", { name: "Edit hub-login" });
    await user.click(within(dialog).getByRole("combobox", { name: /^Type/ }));
    await user.click(await screen.findByRole("option", { name: "Bearer" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr1"),
      ).toEqual([{ scheme: "bearer", username: "" }]),
    );
  });

  it("puts a taken name on its field", async () => {
    stubRegistriesApi(
      world({
        credPatchError: () =>
          failure(
            409,
            "conflict",
            "an upstream credential with this name already exists",
            [{ field: "name", message: "already in use" }],
          ),
      }),
    );
    const { user } = renderPage(admin, { edit: "cr2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Edit ghcr-token",
    });
    const name = within(dialog).getByLabelText(/^Name/);
    await user.clear(name);
    await user.type(name, "hub-login");
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(
      await within(dialog).findAllByText(
        "An upstream credential with this name already exists. Choose another name.",
      ),
    ).not.toHaveLength(0);
  });
});

describe("Credentials: upstream rate limit", () => {
  const limited = () =>
    world({
      credentials: CREDS.map((c) =>
        c.id === "cr2"
          ? { ...c, upstream_rate_limit: { requests_per_second: 5, burst: 10 } }
          : { ...c },
      ),
    });
  const editCr2 = async () =>
    screen.findByRole("dialog", { name: "Edit ghcr-token" });
  const save = (user: User, dialog: HTMLElement) =>
    user.click(within(dialog).getByRole("button", { name: "Save changes" }));
  const patches = (fn: ReturnType<typeof stubRegistriesApi>) =>
    calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr2");

  it("sets a rate on a credential, leaving the burst to the server", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "cr2" });
    const dialog = await editCr2();
    expect(
      within(dialog).getByText(/every mirror that uses it/),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(/can only lower Kurra's rate/),
    ).toBeInTheDocument();
    await user.type(
      within(dialog).getByLabelText(/^Upstream rate limit/),
      "2.5",
    );
    await save(user, dialog);
    await waitFor(() =>
      expect(patches(fn)).toEqual([
        { upstream_rate_limit: { requests_per_second: 2.5 } },
      ]),
    );
  });

  it("changes the burst of a limit", async () => {
    const fn = stubRegistriesApi(limited());
    const { user } = renderPage(admin, { edit: "cr2" });
    const dialog = await editCr2();
    expect(within(dialog).getByLabelText(/^Upstream rate limit/)).toHaveValue(
      "5",
    );
    const burst = within(dialog).getByLabelText(/^Upstream burst/);
    expect(burst).toHaveValue("10");
    await user.clear(burst);
    await user.type(burst, "20");
    await save(user, dialog);
    await waitFor(() =>
      expect(patches(fn)).toEqual([
        { upstream_rate_limit: { requests_per_second: 5, burst: 20 } },
      ]),
    );
  });

  it("removes a limit when both fields are emptied", async () => {
    const fn = stubRegistriesApi(limited());
    const { user } = renderPage(admin, { edit: "cr2" });
    const dialog = await editCr2();
    await user.clear(within(dialog).getByLabelText(/^Upstream rate limit/));
    await user.clear(within(dialog).getByLabelText(/^Upstream burst/));
    await save(user, dialog);
    await waitFor(() =>
      expect(patches(fn)).toEqual([{ upstream_rate_limit: null }]),
    );
  });

  it("validates before sending", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "cr2" });
    const dialog = await editCr2();
    await user.type(within(dialog).getByLabelText(/^Upstream burst/), "4");
    await save(user, dialog);
    expect(
      await within(dialog).findByText(
        "Enter an upstream rate limit to set a burst.",
      ),
    ).toBeInTheDocument();
    await user.type(
      within(dialog).getByLabelText(/^Upstream rate limit/),
      "20000",
    );
    await save(user, dialog);
    expect(
      await within(dialog).findByText(
        "Enter a number more than 0 and at most 10,000.",
      ),
    ).toBeInTheDocument();
    expect(patches(fn)).toEqual([]);
  });

  it("is shown in the details panel", async () => {
    stubRegistriesApi(limited());
    renderPage(admin, { credential: "cr2" });
    const drawer = await screen.findByRole("dialog", { name: "ghcr-token" });
    expect(drawer).toHaveTextContent(
      "5 requests per second, up to 10 at once, shared by every mirror using it",
    );
  });

  it("has a column in the ledger, sorted by rate with none last", async () => {
    stubRegistriesApi(
      world({
        credentials: CREDS.map((c) =>
          c.id === "cr1"
            ? {
                ...c,
                upstream_rate_limit: { requests_per_second: 10, burst: 10 },
              }
            : c.id === "cr2"
              ? {
                  ...c,
                  upstream_rate_limit: { requests_per_second: 2.5, burst: 3 },
                }
              : { ...c },
        ),
      }),
    );
    renderPage(admin, { sort: "ratelimit", dir: "asc" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    const col = within(t)
      .getAllByRole("columnheader")
      .findIndex((h) => h.textContent?.includes("Rate limit"));
    expect(col).toBeGreaterThan(0);
    const cell = (name: string) =>
      rowOf(t, name).querySelectorAll("[role=cell],[role=rowheader]")[col]
        ?.textContent;
    expect(cell("hub-login")).toBe("10/s, burst 10");
    expect(cell("ghcr-token")).toBe("2.5/s, burst 3");
    expect(cell("cargo-key")).toBe("–");
    expect(await rowNames()).toEqual(["ghcr-token", "hub-login", "cargo-key"]);
  });
});

describe("Credentials: rotate secret", () => {
  it("sends only the new secret, says how many mirrors pick it up, and leaves no trace", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await openMenu(user, "hub-login", "Rotate secret");
    const dialog = await screen.findByRole("dialog", {
      name: "Rotate secret for hub-login",
    });
    await waitFor(() => expect(dialog).toHaveTextContent("3 mirrors"));
    expect(dialog).toHaveTextContent("can't be recovered");
    expect(dialog).toHaveTextContent("recorded in the audit log");
    const box = dialog.querySelector(
      'input[name="secret"]',
    ) as HTMLInputElement;
    expect(box).toHaveValue("");
    await user.click(box);
    await user.paste(SECRET2);
    await user.click(
      within(dialog).getByRole("button", { name: "Rotate secret" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr1"),
      ).toEqual([{ secret: SECRET2 }]),
    );
    expect(
      await screen.findByText("Secret rotated for hub-login"),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expectNoSecret(SECRET2);
  });

  it("needs a secret", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { rotate: "cr3" });
    const dialog = await screen.findByRole("dialog", {
      name: "Rotate secret for cargo-key",
    });
    const submit = within(dialog).getByRole("button", {
      name: "Rotate secret",
    });
    expect(submit).toHaveAttribute("aria-disabled", "true");
    await user.type(
      dialog.querySelector('input[name="secret"]') as HTMLInputElement,
      "x",
    );
    await user.clear(
      dialog.querySelector('input[name="secret"]') as HTMLInputElement,
    );
    expect(
      calls(fn, "PATCH", "/api/v1/tenants/t1/upstream-credentials/cr3"),
    ).toEqual([]);
  });

  it("shows a failure without echoing the secret", async () => {
    stubRegistriesApi(
      world({ credPatchError: () => failure(500, "internal_error", "boom") }),
    );
    const { user } = renderPage(admin, { rotate: "cr3" });
    const dialog = await screen.findByRole("dialog", {
      name: "Rotate secret for cargo-key",
    });
    const box = dialog.querySelector(
      'input[name="secret"]',
    ) as HTMLInputElement;
    await user.click(box);
    await user.paste(SECRET2);
    await user.click(
      within(dialog).getByRole("button", { name: "Rotate secret" }),
    );
    expect(
      (await within(dialog).findAllByText(/Couldn't rotate the secret/)).length,
    ).toBeGreaterThan(0);
    expect(screen.queryByText(new RegExp(SECRET2))).toBeNull();
  });
});

describe("Credentials: delete", () => {
  it("deletes an unused credential after typing its name", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await openMenu(user, "cargo-key", "Delete upstream credential");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("cargo-key");
    expect(dialog).toHaveTextContent("No mirror uses this upstream credential");
    const confirm = within(dialog).getByRole("button", {
      name: "Delete upstream credential",
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "cargo-key");
    await user.click(
      within(dialog).getByRole("button", {
        name: "Delete upstream credential",
      }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            new URL(String(u), "http://x").pathname ===
              "/api/v1/tenants/t1/upstream-credentials/cr3" &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("cargo-key deleted")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("cargo-key")).toBeNull());
  });

  it("refuses a credential a mirror uses, lists the mirrors with links, and sends no delete", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await openMenu(user, "ghcr-token", "Delete upstream credential");
    const dialog = await screen.findByRole("dialog", {
      name: "Can't delete ghcr-token",
    });
    expect(dialog).toHaveTextContent(
      "1 mirror still uses this upstream credential",
    );
    expect(
      within(dialog).getByRole("link", { name: "Mirror old" }),
    ).toHaveAttribute(
      "href",
      "/dashboard/registry/mirrors?mirror=old&state=removed",
    );
    expect(dialog).toHaveTextContent("Removed");
    expect(dialog).toHaveTextContent("Removed mirrors count too");
    expect(within(dialog).queryByRole("textbox")).toBeNull();
    expect(
      within(dialog).queryByRole("button", {
        name: "Delete upstream credential",
      }),
    ).toBeNull();
    expect(
      fn.mock.calls.some(([, i]) => (i as RequestInit)?.method === "DELETE"),
    ).toBe(false);
  });

  it("turns the server's 409 into the same list when the usage went stale", async () => {
    const stale = world();
    stubRegistriesApi(stale);
    const { user } = renderPage(blind);
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    // A mirror starts using the credential after the list was read.
    stale.registries.push(
      reg({ id: "late", slug: "late", upstream_credential_id: "cr3" }),
    );
    await openMenu(user, "cargo-key", "Delete upstream credential");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "cargo-key");
    await user.click(
      within(dialog).getByRole("button", {
        name: "Delete upstream credential",
      }),
    );
    const blocked = await screen.findByRole("dialog", {
      name: "Can't delete cargo-key",
    });
    expect(blocked).toHaveTextContent(
      "1 mirror still uses this upstream credential",
    );
    // This person cannot read the mirrors, so only the id the server named is shown.
    expect(blocked).toHaveTextContent("late");
  });

  it("keeps the confirmation open and shows another failure", async () => {
    stubRegistriesApi(
      world({ credDeleteError: () => failure(500, "internal_error", "boom") }),
    );
    const { user } = renderPage();
    await openMenu(user, "cargo-key", "Delete upstream credential");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "cargo-key");
    await user.click(
      within(dialog).getByRole("button", {
        name: "Delete upstream credential",
      }),
    );
    expect(
      await within(dialog).findByText(/Couldn't delete cargo-key/),
    ).toBeInTheDocument();
  });

  it("closes the drawer after deleting the open credential", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { credential: "cr3" });
    const drawer = await screen.findByRole("dialog", { name: "cargo-key" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent(
        "No mirror uses this upstream credential",
      ),
    );
    await user.click(
      within(drawer).getByRole("button", {
        name: "Delete upstream credential",
      }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "cargo-key");
    await user.click(
      within(dialog).getByRole("button", {
        name: "Delete upstream credential",
      }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "cargo-key" })).toBeNull(),
    );
  });
});
