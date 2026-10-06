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
import type { GovernanceSearch } from "./governance-state";

// The English copy the page shows, spelled out so a wording change fails a test on purpose.
const SERVER_ERROR = "Something went wrong on the server. Try again.";
const t = {
  lensLabel: "Decision",
  tableLabel: (lens: "quarantine" | "block") =>
    lens === "quarantine" ? "Quarantined packages" : "Blocked packages",
  allVersions: "All versions",
  notRecorded: "Not recorded",
  clearName: (target: string) => `Clear decision on ${target}`,
  blockName: (target: string) => `Block ${target}`,
  clearTitle: "Clear manual decision?",
  clearConfirm: "Clear decision",
  blockTitle: "Block package?",
  blockConfirm: "Block package",
  cleared: (name: string) => `Cleared the decision on ${name}`,
  blocked: (name: string) => `Blocked ${name}`,
  clearFailed: (name: string, reason: string) =>
    `Couldn't clear the decision on ${name}. ${reason}`,
  searchLabel: "Search manual decisions",
  searchChip: (q: string) => `Search: ${q}`,
  chip: (label: string, value: string) => `${label}: ${value}`,
  filterEcosystem: "Ecosystem",
  filterSetBy: "Set by",
  emptyQuarantineTitle: "No quarantined packages",
  emptyAction: "Find a package",
  detailScopeOne: (v: string) => `Version ${v}`,
  bulkClear: "Clear",
  bulkBlock: "Block",
  bulkFailed: (reason: string) => `Some decisions weren't changed. ${reason}`,
  bulkBatchFailed: (reason: string) => `No decisions were changed. ${reason}`,
  validation: "Some values aren't valid. Correct them, then try again.",
  lockedTitle: "Governance isn't in your plan",
  lockedAction: "Contact sales",
  noPermissionTitle: "You need access to view governance",
};

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read", "governance:write", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
};
const reader: Me = {
  ...me,
  permissions: ["governance:read", "entitlements:read"],
};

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
  /** A newer server: `meta.batch`, the batch route and the release reason. */
  batch?: boolean;
  /** The batch route answers with this error (all or nothing: nothing is applied). */
  failBatch?: number;
  /** The tenant's view of the plan answers with this status (404: an older server without the route). */
  tenantPlanStatus?: number;
}

function stubApi(world: World = {}) {
  let list = [...(world.overrides ?? OVERRIDES)];
  let failList = world.failList ?? 0;
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    if (
      url.pathname === "/api/v1/tenants/t1/entitlements" &&
      world.tenantPlanStatus
    )
      return json(
        { error: { code: "not_found", message: "not found" } },
        world.tenantPlanStatus,
      );
    if (url.pathname.endsWith("/entitlements"))
      return json({ artifact_governance: world.licensed ?? true });
    if (url.pathname.endsWith("/artifacts/governance/batch")) {
      if (!world.batch)
        return json(
          { error: { code: "not_found", message: "not found" } },
          404,
        );
      if (world.failBatch)
        return json(
          {
            error: { code: "validation_error", message: "entry 1 is invalid" },
          },
          world.failBatch,
        );
      const { entries } = JSON.parse(String(init?.body)) as {
        entries: (GovernanceOverride & { action: "set" | "clear" })[];
      };
      const same = (a: GovernanceOverride, b: GovernanceOverride) =>
        a.ecosystem === b.ecosystem &&
        a.name === b.name &&
        (a.version ?? "") === (b.version ?? "");
      for (const e of entries) {
        list = list.filter((o) => !same(o, e));
        if (e.action === "set")
          list.push({ ...e, set_by: "ada", set_at: "2026-09-30T00:00:00Z" });
      }
      return json({
        data: entries.map((_, index) => ({ index, status: "applied" })),
      });
    }
    if (url.pathname.endsWith("/artifacts/governance")) {
      if (method === "GET") {
        if (world.listStatus)
          return json(
            { error: { code: "x", message: "no" } },
            world.listStatus,
          );
        if (failList > 0) {
          failList -= 1;
          return json(
            { error: { code: "internal_error", message: "boom" } },
            500,
          );
        }
        return json(
          world.batch
            ? {
                data: list,
                meta: { total: list.length, has_more: false, batch: true },
              }
            : { data: list },
        );
      }
      if (world.failWrites)
        return json(
          {
            error: { code: "internal_error", message: "database unavailable" },
          },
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
      !String(u).includes("/governance/batch") &&
      ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );

const batchCalls = (fn: ReturnType<typeof stubApi>) =>
  fn.mock.calls.filter(([u]) => String(u).includes("/governance/batch"));
const bodyOf = (call: unknown[]) =>
  JSON.parse(String((call[1] as RequestInit).body));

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
    expect(screen.getByRole("radio", { name: /Quarantined.*3/ })).toBeChecked();
    expect(screen.getByRole("radio", { name: /Blocked.*2/ })).toBeDefined();
    expect(within(el).getByText("3.3.6")).toBeInTheDocument();
    expect(within(el).getAllByText(t.allVersions).length).toBe(2);
  });

  it("switches to the denylist through the URL state and shows automated entries without actions", async () => {
    stubApi();
    const onChange = vi.fn();
    const { user } = renderPage({ onChange }, me);
    await table();
    await user.click(screen.getByRole("radio", { name: /Blocked/ }));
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
        name: /Clear/,
      }),
    ).toBeNull();
    expect(
      within(automated as HTMLElement).getByText(t.notRecorded),
    ).toBeInTheDocument();
    const manual = within(el).getByText("colors").closest("[role=row]")!;
    expect(
      within(manual as HTMLElement).getByRole("button", {
        name: t.clearName("colors 1.4.1"),
      }),
    ).toBeInTheDocument();
    // A blocked package is already blocked: no Block action.
    expect(within(el).queryByRole("button", { name: /^Block / })).toBeNull();
  });

  it("writes lens, search and filters to the URL state, and a new lens drops the sort", async () => {
    stubApi();
    const onChange = vi.fn();
    const { user } = renderPage(
      { initial: { sort: "name", dir: "asc" }, onChange },
      me,
    );
    await table();
    await user.click(screen.getByRole("radio", { name: /Blocked/ }));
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
    expect(await screen.findByText(t.emptyQuarantineTitle)).toBeInTheDocument();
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
        name: t.clearName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.clearTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.clearConfirm }),
    );
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    const q = new URL(String(calls(fn, "DELETE")[0]![0]), "http://x")
      .searchParams;
    expect(q.get("name")).toBe("left-pad");
    expect(q.get("ecosystem")).toBe("npm");
    expect(q.has("version")).toBe(false);
    expect(await screen.findByText(t.cleared("left-pad"))).toBeInTheDocument();
    // The list is refetched: the row is gone and the count fell.
    await waitFor(() =>
      expect(
        screen.getByRole("radio", { name: /Quarantined.*2/ }),
      ).toBeChecked(),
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
        name: t.blockName("event-stream 3.3.6"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.blockTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.blockConfirm }),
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
      await screen.findByText(t.blocked("event-stream")),
    ).toBeInTheDocument();
  });

  it("keeps the confirmation open with the server's message when the write fails", async () => {
    stubApi({ failWrites: true });
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.clearName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.clearTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.clearConfirm }),
    );
    expect(
      await within(dialog).findByText(t.clearFailed("left-pad", SERVER_ERROR)),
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
    await user.click(within(bar).getByRole("button", { name: t.bulkClear }));
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(2));
    expect(await screen.findAllByText(/Cleared 2 packages/)).not.toHaveLength(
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
    await user.click(within(bar).getByRole("button", { name: t.bulkBlock }));
    await waitFor(() => expect(calls(fn, "POST")).toHaveLength(1));
    expect(
      JSON.parse(String((calls(fn, "POST")[0]![1] as RequestInit).body))
        .decision,
    ).toBe("block");
    expect(await screen.findAllByText(/Blocked 1 package/)).not.toHaveLength(0);
  });

  it("skips automated entries in a bulk release and says so", async () => {
    const fn = stubApi();
    const { user } = renderPage({ initial: { decision: "block" } });
    const el = await table(t.tableLabel("block"));
    await within(el).findByText("colors");
    await user.click(rowBox(el, "colors"));
    await user.click(rowBox(el, "flatmap-stream"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkClear }));
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    expect(await screen.findAllByText(/Cleared 1 package/)).not.toHaveLength(0);
    expect(screen.getAllByText(/1 skipped because/).length).toBeGreaterThan(0);
  });

  it("reports a partial bulk failure without losing the selection", async () => {
    stubApi({ failWrites: true });
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "left-pad"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkClear }));
    expect(
      await screen.findByText(t.bulkFailed(SERVER_ERROR)),
    ).toBeInTheDocument();
  });
});

describe("an older server (no meta, no batch route)", () => {
  it("offers no Reason field and releases a selection with one call per row", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.clearName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.clearTitle,
    });
    expect(
      within(dialog).queryByRole("textbox", { name: /Reason/ }),
    ).toBeNull();
    await user.click(
      within(dialog).getByRole("button", { name: t.clearConfirm }),
    );
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    expect(
      new URL(String(calls(fn, "DELETE")[0]![0]), "http://x").searchParams.has(
        "reason",
      ),
    ).toBe(false);
    expect(batchCalls(fn)).toHaveLength(0);
  });
});

describe("a server with the batch route", () => {
  it("records an optional reason on a single Release, and Undo sets the same decision and reason again", async () => {
    const fn = stubApi({ batch: true });
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.clearName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.clearTitle,
    });
    await user.type(
      within(dialog).getByRole("textbox", { name: /Reason/ }),
      "false positive",
    );
    await user.click(
      within(dialog).getByRole("button", { name: t.clearConfirm }),
    );
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    const q = new URL(String(calls(fn, "DELETE")[0]![0]), "http://x")
      .searchParams;
    expect(q.get("reason")).toBe("false positive");
    await user.click(
      (await screen.findAllByRole("button", { name: "Undo" }))[0]!,
    );
    await waitFor(() => expect(calls(fn, "POST")).toHaveLength(1));
    expect(bodyOf(calls(fn, "POST")[0]!)).toEqual({
      ecosystem: "npm",
      name: "left-pad",
      decision: "quarantine",
      reason: "left-pad looked wrong",
    });
  });

  it("sends no reason when the field is left empty", async () => {
    const fn = stubApi({ batch: true });
    const { user } = renderPage();
    const el = await table();
    await user.click(
      await within(el).findByRole("button", {
        name: t.clearName("left-pad"),
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: t.clearTitle,
    });
    await user.click(
      within(dialog).getByRole("button", { name: t.clearConfirm }),
    );
    await waitFor(() => expect(calls(fn, "DELETE")).toHaveLength(1));
    expect(
      new URL(String(calls(fn, "DELETE")[0]![0]), "http://x").searchParams.has(
        "reason",
      ),
    ).toBe(false);
  });

  it("releases a selection in one atomic request with the reason, and Undo is one request too", async () => {
    const fn = stubApi({ batch: true });
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "event-stream"));
    await user.click(rowBox(el, "requests"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkClear }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/Clear 2 packages\?/)).toBeInTheDocument();
    await user.type(
      within(dialog).getByRole("textbox", { name: /Reason/ }),
      "reviewed",
    );
    await user.click(
      within(dialog).getByRole("button", { name: /^Clear 2 packages$/ }),
    );
    await waitFor(() => expect(batchCalls(fn)).toHaveLength(1));
    expect(bodyOf(batchCalls(fn)[0]!)).toEqual({
      entries: [
        {
          action: "clear",
          ecosystem: "npm",
          name: "event-stream",
          version: "3.3.6",
          reason: "reviewed",
        },
        {
          action: "clear",
          ecosystem: "pypi",
          name: "requests",
          reason: "reviewed",
        },
      ],
    });
    expect(calls(fn, "DELETE")).toHaveLength(0);
    expect(await screen.findAllByText(/Cleared 2 packages/)).not.toHaveLength(
      0,
    );
    await user.click(screen.getAllByRole("button", { name: "Undo" })[0]!);
    await waitFor(() => expect(batchCalls(fn)).toHaveLength(2));
    const undo = bodyOf(batchCalls(fn)[1]!).entries;
    expect(undo).toEqual([
      {
        action: "set",
        ecosystem: "npm",
        name: "event-stream",
        version: "3.3.6",
        decision: "quarantine",
        reason: "event-stream looked wrong",
      },
      {
        action: "set",
        ecosystem: "pypi",
        name: "requests",
        decision: "quarantine",
        reason: "requests looked wrong",
      },
    ]);
  });

  it("escalates a selection through the batch route without a confirmation", async () => {
    const fn = stubApi({ batch: true });
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "left-pad"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkBlock }));
    await waitFor(() => expect(batchCalls(fn)).toHaveLength(1));
    expect(bodyOf(batchCalls(fn)[0]!).entries).toEqual([
      {
        action: "set",
        ecosystem: "npm",
        name: "left-pad",
        decision: "block",
        reason: "left-pad looked wrong",
      },
    ]);
  });

  it("is all or nothing: a rejected batch changes nothing and keeps the whole selection", async () => {
    const fn = stubApi({ batch: true, failBatch: 422 });
    const { user } = renderPage();
    const el = await table();
    await within(el).findByText("left-pad");
    await user.click(rowBox(el, "event-stream"));
    await user.click(rowBox(el, "requests"));
    const bar = await screen.findByRole("region", { name: "Bulk actions" });
    await user.click(within(bar).getByRole("button", { name: t.bulkBlock }));
    expect(
      await screen.findByText(t.bulkBatchFailed(t.validation)),
    ).toBeInTheDocument();
    expect(batchCalls(fn)).toHaveLength(1);
    expect(calls(fn, "POST")).toHaveLength(0);
    expect(screen.getByText(/2 selected/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Quarantined.*3/ })).toBeChecked();
  });
});

describe("who set it", () => {
  const people = [
    row("left-pad", "quarantine", {
      set_by: "u-ada",
      set_by_id: "u-ada",
      set_by_name: "ada@example.com",
    }),
    row("requests", "quarantine", {
      ecosystem: "pypi",
      set_by: "u-bob",
      set_by_id: "u-bob",
      set_by_name: "bob@example.com",
    }),
  ];

  it("shows the display name and filters by the person's id", async () => {
    stubApi({ overrides: people, batch: true });
    const onChange = vi.fn();
    renderPage({ initial: { by: "u-bob" }, onChange });
    const el = await table();
    await within(el).findByText("requests");
    expect(names(el)).toEqual(["requests"]);
    expect(within(el).getByText("bob@example.com")).toBeInTheDocument();
    expect(
      screen.getByText(t.chip(t.filterSetBy, "bob@example.com")),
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
    expect(within(el).queryByRole("button", { name: /Clear/ })).toBeNull();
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

  it("without an organization role the plan is unknown: never asked for, never locked, the server decides", async () => {
    const fn = stubApi({ licensed: false });
    renderPage({}, { ...me, permissions: ["governance:read"] });
    await waitFor(() => expect(calls(fn, "GET").length).toBeGreaterThan(0));
    expect(screen.queryByText(t.lockedTitle)).toBeNull();
    expect(
      fn.mock.calls.some(([u]) => String(u).endsWith("/entitlements")),
    ).toBe(false);
  });

  it("a tenant admin without an organization role reads the tenant's view of the plan and sees the locked state", async () => {
    const fn = stubApi({ licensed: false });
    renderPage({}, { ...me, permissions: ["governance:read", "tenants:read"] });
    expect(await screen.findByText(t.lockedTitle)).toBeInTheDocument();
    const urls = fn.mock.calls.map(
      ([u]) => new URL(String(u), "http://x").pathname,
    );
    expect(urls).toContain("/api/v1/tenants/t1/entitlements");
    expect(urls).not.toContain("/api/v1/organizations/o1/entitlements");
    expect(calls(fn, "GET")).toHaveLength(0);
  });

  it("a tenant view the server doesn't have (404) leaves the plan unknown: the queue loads", async () => {
    stubApi({ licensed: false, tenantPlanStatus: 404 });
    renderPage({}, { ...me, permissions: ["governance:read", "tenants:read"] });
    expect(await screen.findByText("left-pad")).toBeInTheDocument();
    expect(screen.queryByText(t.lockedTitle)).toBeNull();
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
    expect(
      await screen.findByText(/^Couldn't load manual decisions\./),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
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
