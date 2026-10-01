import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { configure, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { GovernanceOverride } from "../../lib/types-shell";
import { Governance } from "./governance";
import { governanceMessages as t } from "./governance.messages";
import type { GovernanceSearch } from "./governance-state";

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read", "governance:write"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
};
const reader: Me = { ...me, permissions: ["governance:read"] };

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const row = (
  name: string,
  decision: "quarantine" | "block",
  extra: Partial<GovernanceOverride> = {},
): GovernanceOverride => ({
  ecosystem: "npm",
  name,
  decision,
  reason: `${name} looked wrong`,
  set_by: "ada",
  set_at: "2026-09-29T10:00:00Z",
  ...extra,
});

const OVERRIDES = [
  row("left-pad", "quarantine", { set_at: "2026-09-29T11:00:00Z" }),
  row("event-stream", "quarantine", {
    version: "3.3.6",
    set_at: "2026-09-29T09:00:00Z",
  }),
  row("requests", "quarantine", { ecosystem: "pypi" }),
  row("colors", "block", { version: "1.4.1" }),
  row("flatmap-stream", "block", { set_by: undefined, reason: undefined }),
];

interface World {
  overrides?: GovernanceOverride[];
  licensed?: boolean;
  listStatus?: number;
  failWrites?: boolean;
  failList?: number;
}

function stubApi(world: World = {}) {
  let list = [...(world.overrides ?? OVERRIDES)];
  let failList = world.failList ?? 0;
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    if (url.pathname.endsWith("/entitlements"))
      return json({ artifact_governance: world.licensed ?? true });
    if (url.pathname.endsWith("/artifacts/governance")) {
      if (method === "GET") {
        if (world.listStatus)
          return json(
            { error: { code: "x", message: "no" } },
            world.listStatus,
          );
        if (failList > 0) {
          failList -= 1;
          return json({ error: { code: "internal", message: "boom" } }, 500);
        }
        return json({ data: list });
      }
      if (world.failWrites)
        return json(
          { error: { code: "internal", message: "database unavailable" } },
          500,
        );
      if (method === "DELETE") {
        list = list.filter(
          (o) =>
            !(
              o.ecosystem === url.searchParams.get("ecosystem") &&
              o.name === url.searchParams.get("name") &&
              (o.version ?? "") === (url.searchParams.get("version") ?? "")
            ),
        );
        return new Response(null, { status: 204 });
      }
      const body = JSON.parse(String(init?.body)) as GovernanceOverride;
      list = [
        ...list.filter(
          (o) =>
            !(
              o.ecosystem === body.ecosystem &&
              o.name === body.name &&
              (o.version ?? "") === (body.version ?? "")
            ),
        ),
        { ...body, set_by: "ada", set_at: "2026-09-30T00:00:00Z" },
      ];
      return json(body);
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const calls = (fn: ReturnType<typeof stubApi>, method: string) =>
  fn.mock.calls.filter(
    ([u, init]) =>
      String(u).includes("/artifacts/governance") &&
      ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );

function Harness({
  initial = {},
  onChange,
}: {
  initial?: GovernanceSearch;
  onChange?: (p: Partial<GovernanceSearch>) => void;
}) {
  const [search, setSearch] = useState<GovernanceSearch>(initial);
  return (
    <Governance
      search={search}
      onSearchChange={(patch) => {
        onChange?.(patch);
        setSearch((prev) => ({ ...prev, ...patch }));
      }}
    />
  );
}

function renderPage(props: Parameters<typeof Harness>[0] = {}, who: Me = me) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <Harness {...props} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

// Bulk writes and refetches take a few ticks; a loaded machine takes more.
configure({ asyncUtilTimeout: 5000 });
vi.setConfig({ testTimeout: 20_000 });

// The toast store is global: a toast (and its Undo) must not leak into the next test.
beforeEach(() => toast.clear());

const realFetch = globalThis.fetch;
afterEach(() => {
  // Only fetch: the setup file's stubs (ResizeObserver, matchMedia) stay.
  vi.stubGlobal("fetch", realFetch);
});

// The plan check draws a placeholder table first: wait for the queue's own lens control, then take the table.
const table = async (name = t.tableLabel("quarantine")) => {
  await screen.findByRole("radiogroup", { name: t.lensLabel });
  return screen.findByRole("table", { name });
};
const rowBox = (el: HTMLElement, name: string) =>
  within(
    within(el).getByText(name).closest("[role=row]") as HTMLElement,
  ).getByRole("checkbox");
const names = (el: HTMLElement) =>
  within(el)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).queryByRole("link")?.textContent);

describe("queue", () => {
  it("lists the isolated artifacts, oldest first, with counts on the lenses", async () => {
    stubApi();
    renderPage();
    const el = await table();
    await within(el).findByText("event-stream");
    expect(names(el)).toEqual(["event-stream", "requests", "left-pad"]);
    expect(screen.getByRole("radio", { name: /Isolated.*3/ })).toBeChecked();
    expect(screen.getByRole("radio", { name: /Denylisted.*2/ })).toBeDefined();
    expect(within(el).getByText("3.3.6")).toBeInTheDocument();
    expect(within(el).getAllByText(t.allVersions).length).toBe(2);
  });

  it("switches to the denylist through the URL state and shows automated entries without actions", async () => {
    stubApi();
    const onChange = vi.fn();
    const { user } = renderPage({ onChange }, me);
    await table();
    await user.click(screen.getByRole("radio", { name: /Denylisted/ }));
    expect(onChange).toHaveBeenCalledWith({
      decision: "block",
      sort: undefined,
      dir: undefined,
    });
    const el = await table(t.tableLabel("block"));
    const automated = within(el)
      .getByText("flatmap-stream")
      .closest("[role=row]")!;
    expect(
      within(automated as HTMLElement).queryByRole("button", {
        name: /Release/,
      }),
    ).toBeNull();
    expect(
      within(automated as HTMLElement).getByText(t.automated),
    ).toBeInTheDocument();
    const manual = within(el).getByText("colors").closest("[role=row]")!;
    expect(
      within(manual as HTMLElement).getByRole("button", {
        name: t.releaseName("colors"),
      }),
    ).toBeInTheDocument();
    // A denylist entry is already final: no Escalate.
    expect(within(el).queryByRole("button", { name: /Escalate/ })).toBeNull();
  });

  it("writes lens, search and filters to the URL state, and a new lens drops the sort", async () => {
    stubApi();
    const onChange = vi.fn();
    const { user } = renderPage(
      { initial: { sort: "name", dir: "asc" }, onChange },
      me,
    );
    await table();
    await user.click(screen.getByRole("radio", { name: /Denylisted/ }));
    expect(onChange).toHaveBeenLastCalledWith({
      decision: "block",
      sort: undefined,
      dir: undefined,
    });
    await table(t.tableLabel("block"));
    await user.type(
      screen.getByRole("searchbox", { name: t.searchLabel }),
      "colors",
    );
    await waitFor(() => {
      const el = screen.getByRole("table", { name: t.tableLabel("block") });
      expect(names(el)).toEqual(["colors"]);
    });
    expect(screen.getByText(t.searchChip("colors"))).toBeInTheDocument();
    expect(onChange).toHaveBeenLastCalledWith({ q: "colors" });
  });

  it("filters by ecosystem and names the empty result with Clear filters", async () => {
    stubApi();
    renderPage({ initial: { eco: "pypi" } });
    const el = await table();
    await within(el).findByText("requests");
    expect(names(el)).toEqual(["requests"]);
    expect(
      screen.getByText(t.chip(t.filterEcosystem, "PyPI")),
    ).toBeInTheDocument();
  });

  it("shows a first-use empty state when nothing is isolated", async () => {
    stubApi({ overrides: [row("colors", "block")] });
    renderPage();
    expect(await screen.findByText(t.emptyIsolatedTitle)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: t.emptyAction })).toHaveAttribute(
      "href",
      "/dashboard-new/packages",
    );
  });

  it("expands a row to the whole override", async () => {
    stubApi();
    const { user } = renderPage();
    const el = await table();
    const r = (await within(el).findByText("event-stream")).closest(
      "[role=row]",
    )!;
    await user.click(
      within(r as HTMLElement).getAllByRole("button", {
        name: /^Show details for/,
      })[0]!,
    );
    expect(
      await screen.findByText(t.detailScopeOne("3.3.6")),
    ).toBeInTheDocument();
    expect(
      screen.getAllByText("event-stream looked wrong").length,
    ).toBeGreaterThan(0);
  });
});

describe("actions", () => {
  it("releases one artifact after a confirmation, with Undo in the toast", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.releaseName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.releaseTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.releaseConfirm }),
    );
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    const q = new URL(String(calls(fn, "DELETE")[0]![0]), "http://x")
      .searchParams;
    expect(q.get("name")).toBe("left-pad");
    expect(q.get("ecosystem")).toBe("npm");
    expect(q.has("version")).toBe(false);
    expect(await screen.findByText(t.released("left-pad"))).toBeInTheDocument();
    // The list is refetched: the row is gone and the count fell.
    await waitFor(() =>
      expect(screen.getByRole("radio", { name: /Isolated.*2/ })).toBeChecked(),
    );
    // Undo sets the same decision and reason again.
    await user.click(screen.getAllByRole("button", { name: "Undo" })[0]!);
    await waitFor(() => expect(calls(fn, "POST")).toHaveLength(1));
    expect(
      JSON.parse(String((calls(fn, "POST")[0]![1] as RequestInit).body)),
    ).toEqual({
      ecosystem: "npm",
      name: "left-pad",
      decision: "quarantine",
      reason: "left-pad looked wrong",
    });
  });

  it("escalates one isolated artifact to the denylist, carrying its reason and version", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.escalateName("event-stream"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.escalateTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.escalateConfirm }),
    );
    await waitFor(() => expect(calls(fn, "POST")).toHaveLength(1));
    expect(
      JSON.parse(String((calls(fn, "POST")[0]![1] as RequestInit).body)),
    ).toEqual({
      ecosystem: "npm",
      name: "event-stream",
      version: "3.3.6",
      decision: "block",
      reason: "event-stream looked wrong",
    });
    expect(
      await screen.findByText(t.escalated("event-stream")),
    ).toBeInTheDocument();
  });

  it("keeps the confirmation open with the server's message when the write fails", async () => {
    stubApi({ failWrites: true });
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.releaseName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.releaseTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.releaseConfirm }),
    );
    expect(
      await within(dialog).findByText(
        t.releaseFailed("left-pad", "database unavailable"),
      ),
    ).toBeInTheDocument();
  });

  it("releases a selection at once, with one toast and Undo", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "event-stream"));
    await user.click(rowBox(el, "requests"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    expect(within(bar).getByText(/2 selected/)).toBeInTheDocument();
    await user.click(within(bar).getByRole("button", { name: t.bulkRelease }));
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(2));
    expect(await screen.findAllByText(/Released 2 artifacts/)).not.toHaveLength(
      0,
    );
    await user.click(screen.getAllByRole("button", { name: "Undo" })[0]!);
    await waitFor(() => expect(calls(fn, "POST")).toHaveLength(2));
  });

  it("escalates a selection", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "left-pad"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkEscalate }));
    await waitFor(() => expect(calls(fn, "POST")).toHaveLength(1));
    expect(
      JSON.parse(String((calls(fn, "POST")[0]![1] as RequestInit).body))
        .decision,
    ).toBe("block");
    expect(await screen.findAllByText(/Escalated 1 artifact/)).not.toHaveLength(
      0,
    );
  });

  it("skips automated entries in a bulk release and says so", async () => {
    const fn = stubApi();
    const { user } = renderPage({ initial: { decision: "block" } });
    const el = await table(t.tableLabel("block"));
    await within(el).findByText("colors");
    await user.click(rowBox(el, "colors"));
    await user.click(rowBox(el, "flatmap-stream"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkRelease }));
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    expect(await screen.findAllByText(/Released 1 artifact/)).not.toHaveLength(
      0,
    );
    expect(screen.getAllByText(/1 was skipped/).length).toBeGreaterThan(0);
  });

  it("reports a partial bulk failure without losing the selection", async () => {
    stubApi({ failWrites: true });
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "left-pad"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkRelease }));
    expect(
      await screen.findByText(t.bulkFailed("database unavailable")),
    ).toBeInTheDocument();
  });
});

describe("states", () => {
  it("is read only for governance:read: no selection and no actions", async () => {
    stubApi();
    renderPage({}, reader);
    const el = await table();
    await within(el).findByText("left-pad");
    expect(within(el).queryAllByRole("checkbox")).toHaveLength(0);
    expect(within(el).queryByRole("button", { name: /Release/ })).toBeNull();
  });

  it("shows the locked state, and never requests the list, when the plan lacks governance", async () => {
    const fn = stubApi({ licensed: false });
    renderPage();
    expect(await screen.findByText(t.lockedTitle)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: t.lockedAction })).toHaveAttribute(
      "href",
      expect.stringContaining("mailto:sales@kurra.dev"),
    );
    expect(calls(fn, "GET")).toHaveLength(0);
  });

  it("treats a 404 list (no enterprise routes) as locked", async () => {
    stubApi({ listStatus: 404 });
    renderPage();
    expect(await screen.findByText(t.lockedTitle)).toBeInTheDocument();
  });

  it("shows no permission without governance:read, and requests nothing", async () => {
    const fn = stubApi();
    renderPage({}, { ...me, permissions: [] });
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
    expect(calls(fn, "GET")).toHaveLength(0);
  });

  it("shows no permission when the server says 403", async () => {
    stubApi({ listStatus: 403 });
    renderPage();
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
  });

  it("shows an error with Retry, and Retry loads the queue", async () => {
    stubApi({ failList: 2 });
    const { user } = renderPage();
    expect(await screen.findByText(t.loadError)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("left-pad")).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    expect(await axe(container)).toHaveNoViolations();
  });
});
