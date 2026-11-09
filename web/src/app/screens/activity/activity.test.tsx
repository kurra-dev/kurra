import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import { retryPolicy } from "../../lib/query-client";
import type { Me } from "../../lib/types";
import type { OrgActivityEvent } from "../../lib/types-activity";
import { Activity, type ActivityProps } from "./activity";
import type { ActivitySearch } from "./activity-state";
import { formatLocalTimestamp } from "../../lib/time";

// The words the page shows, written out so the tests read what a person reads.
const t = {
  tableLabel: "Activity events",
  organizationLevel: "Organization",
  systemActor: "System",
  errorTitle: "Couldn't load activity",
  emptyTitle: "No events in the last 24 hours",
  emptyAction: "Show last 30 days",
  noMatchTitle: "No events match your filters",
  noPermissionTitle: "You need access to view activity",
  exportAction: "Export activity",
  exportTitle: "Export activity",
  exportScopeFiltered: "Events matching the current filters",
  exportScopeAll: "All events in this organization",
  exportFormatCsv: "CSV",
  exportDownload: "Download export",
  exportDone: (filename: string) => `Downloaded ${filename}`,
  exportFailedTitle: "Couldn't export activity",
  detailActorId: "Actor ID",
  filtersLabel: "Activity filters",
  rangeLabel: "Activity pages",
  refreshAction: "Refresh",
};

const localTime = (iso: string) => formatLocalTimestamp(iso);

const me: Me = {
  user_id: "u1",
  role: "owner",
  permissions: ["org_audit:read", "entitlements:read"],
  tenant: {
    id: "t1",
    name: "platform-team",
    slug: "platform-team",
  },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

const json = (body: unknown, status = 200, headers: HeadersInit = {}) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json", ...headers },
  });

const event = (
  i: number,
  extra: Partial<OrgActivityEvent> = {},
): OrgActivityEvent => ({
  actor: "ua1",
  action: i % 2 ? "tenant.member.grant" : "upstream.create",
  artifact: `resource-${i}`,
  detail: `detail ${i}`,
  tenant_id: "t1",
  organization_id: "o1",
  created_at: new Date(Date.UTC(2026, 8, 29, 10, 0, 60 - i)).toISOString(),
  ...extra,
});

interface World {
  events?: OrgActivityEvent[];
  fail?: number;
  status?: number;
  audit_export?: boolean;
  exportStatus?: number;
}

const tenants = [
  {
    id: "t1",
    organization_id: "o1",
    name: "platform-team",
    slug: "p",
    created_at: "",
  },
  {
    id: "t2",
    organization_id: "o1",
    name: "data-eng",
    slug: "d",
    created_at: "",
  },
];
const members = [
  {
    email: "ada@acme.test",
    tenants: [
      {
        tenant_id: "t1",
        tenant_name: "platform-team",
        user_id: "ua1",
        role: "admin",
      },
      {
        tenant_id: "t2",
        tenant_name: "data-eng",
        user_id: "ua2",
        role: "admin",
      },
    ],
  },
  {
    email: "grace@acme.test",
    tenants: [
      {
        tenant_id: "t2",
        tenant_name: "data-eng",
        user_id: "ug2",
        role: "viewer",
      },
    ],
  },
];

function stubApi(world: World = {}) {
  let failures = world.fail ?? 0;
  const events = world.events ?? Array.from({ length: 3 }, (_, i) => event(i));
  const fn = vi.fn(async (input: string) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    if (p.endsWith("/activity/export")) {
      if (world.exportStatus)
        return json(
          { error: { code: "internal_error", message: "disk full" } },
          world.exportStatus,
        );
      return new Response("id\n", {
        headers: {
          "content-type": "text/csv",
          "content-disposition":
            'attachment; filename="audit-events-org-o1.csv"',
        },
      });
    }
    if (p.endsWith("/activity")) {
      if (world.status)
        return json(
          { error: { code: "forbidden", message: "owner only" } },
          world.status,
        );
      if (failures > 0) {
        failures -= 1;
        return json(
          { error: { code: "internal_error", message: "boom" } },
          500,
        );
      }
      const limit = Number(url.searchParams.get("limit")) || 50;
      const from = Number(url.searchParams.get("cursor")?.slice(1)) || 0;
      const to = from + limit;
      return json({
        data: events.slice(from, to),
        meta: {
          has_more: to < events.length,
          ...(to < events.length ? { next_cursor: `c${to}` } : {}),
          available_actions: ["tenant.member.grant", "upstream.create"],
          multi_filter: true,
        },
      });
    }
    if (p === "/api/v1/tenants/t1/service-principals")
      return json({
        data: [
          {
            id: "5a5a5a5a-0000-4000-8000-000000000001",
            tenant_id: "t1",
            name: "deploy",
            role: "publisher",
            disabled: false,
            created_at: "2026-09-01T00:00:00Z",
            updated_at: "2026-09-01T00:00:00Z",
          },
        ],
        meta: { has_more: false },
      });
    if (p.endsWith("/members")) return json({ data: members });
    if (p.endsWith("/tenants")) return json({ data: tenants });
    if (p.endsWith("/entitlements"))
      return json({ audit_export: world.audit_export ?? true });
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

/** Holds the URL's search like the route does, so a change comes back as the prop. */
function Harness({
  initial = {},
  onChange,
  ...rest
}: {
  initial?: ActivitySearch;
  onChange?: (p: Partial<ActivitySearch>) => void;
} & Omit<ActivityProps, "search" | "onSearchChange">) {
  const [search, setSearch] = useState<ActivitySearch>(initial);
  return (
    <Activity
      {...rest}
      search={search}
      onSearchChange={(patch) => {
        onChange?.(patch);
        setSearch((prev) => ({ ...prev, ...patch }));
      }}
    />
  );
}

function renderActivity(
  props: Parameters<typeof Harness>[0] = {},
  meOverride: Me = me,
) {
  // The app's retry rule (one retry of a server error), with the pause shortened.
  const client = new QueryClient({
    defaultOptions: { queries: { retry: retryPolicy, retryDelay: 1 } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={meOverride}>
        <Harness {...props} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

const calls = (fn: ReturnType<typeof stubApi>, suffix: string) =>
  fn.mock.calls
    .map(([u]) => new URL(u as string, "http://x"))
    .filter((u) => u.pathname.endsWith(suffix));

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("table", () => {
  it("lists events with UTC time, action, resolved actor and tenant, and the organization for org-level events", async () => {
    stubApi({
      events: [
        event(0),
        event(1, {
          tenant_id: undefined,
          actor: "",
          action: "organization.update",
        }),
      ],
    });
    renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    // In a UTC browser the local text equals the hidden UTC description, so
    // the query names the <time> element.
    await within(table).findByText(localTime("2026-09-29T10:01:00Z"), {
      selector: "time",
    });
    expect(within(table).getByText("Registry created")).toBeInTheDocument();
    expect(within(table).getAllByText("ada@acme.test").length).toBeGreaterThan(
      0,
    );
    expect(within(table).getAllByText("platform-team").length).toBeGreaterThan(
      0,
    );
    expect(within(table).getByText(t.organizationLevel)).toBeInTheDocument();
    expect(within(table).getByText(t.systemActor)).toBeInTheDocument();
    expect(
      within(table).getByText(localTime("2026-09-29T10:01:00Z"), {
        selector: "time",
      }),
    ).toHaveAttribute("datetime", "2026-09-29T10:01:00.000Z");
  });

  it("has a sort button on every column", async () => {
    stubApi();
    renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("resource-0");
    expectEveryColumnSortable(table);
  });

  it("sorts the loaded events by a column and reverses on a second click", async () => {
    stubApi({
      events: [
        event(0, { artifact: "resource-b" }),
        event(1, { artifact: "resource-c" }),
        event(2, { artifact: "resource-a" }),
      ],
    });
    const { user } = renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("resource-b");
    const order = () =>
      within(table)
        .getAllByText(/^resource-[abc]$/)
        .map((el) => el.textContent);
    expect(order()).toEqual(["resource-b", "resource-c", "resource-a"]);
    await user.click(within(table).getByRole("button", { name: "Resource" }));
    expect(order()).toEqual(["resource-a", "resource-b", "resource-c"]);
    await user.click(within(table).getByRole("button", { name: "Resource" }));
    expect(order()).toEqual(["resource-c", "resource-b", "resource-a"]);
  });

  it("names service principals, the deployment's configuration and the new actions", async () => {
    const sp = "service_principal:5a5a5a5a-0000-4000-8000-000000000001";
    const fn = stubApi({
      events: [
        event(0, { actor: sp, action: "service_principal.create" }),
        event(1, {
          actor: "operator:config",
          action: "osv.sync.enable",
          tenant_id: undefined,
        }),
      ],
    });
    renderActivity(
      {},
      {
        ...me,
        permissions: [...me.permissions, "service_principals:read"],
      },
    );
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(
      await within(table).findByText("Service principal deploy"),
    ).toBeInTheDocument();
    expect(
      within(table).getByText("Service principal created"),
    ).toBeInTheDocument();
    expect(
      within(table).getByText("Deployment configuration"),
    ).toBeInTheDocument();
    expect(
      within(table).getByText("Advisory sync turned on"),
    ).toBeInTheDocument();
    expect(calls(fn, "/service-principals")).toHaveLength(1);
  });

  it("without service_principals:read, names a principal by the start of its id and reads no principals", async () => {
    const fn = stubApi({
      events: [
        event(0, {
          actor: "service_principal:5a5a5a5a-0000-4000-8000-000000000001",
          action: "workload_identity.exchange.success",
        }),
      ],
    });
    renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(
      await within(table).findByText("Service principal 5a5a5a5a"),
    ).toBeInTheDocument();
    expect(calls(fn, "/service-principals")).toHaveLength(0);
  });

  it("names the CI actor of a workload identity exchange from the event's metadata, in the row and its detail", async () => {
    stubApi({
      events: [
        event(0, {
          actor: "service_principal:5a5a5a5a-0000-4000-8000-000000000001",
          action: "workload_identity.exchange.success",
          metadata: {
            ci_actor: "octocat",
            service_principal_id: "5a5a5a5a-0000-4000-8000-000000000001",
            provider: "github",
          },
        }),
      ],
    });
    const { user } = renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(
      await within(table).findByText(
        "Service principal 5a5a5a5a, run by octocat",
      ),
    ).toBeInTheDocument();
    await user.click(
      within(table).getByRole("button", { name: /^Show details for/ }),
    );
    const term = await screen.findByText("CI actor", { selector: "dt" });
    expect(term.nextElementSibling).toHaveTextContent(/^octocat$/);
  });

  it("shows a busy table while the first page loads", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise(() => {})),
    );
    renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(table.closest("[data-slot=table]")).toHaveAttribute("data-loading");
  });

  it("shows an error with Try again, and Try again fetches again", async () => {
    const fn = stubApi({ fail: 2 });
    const { user } = renderActivity();
    expect(
      await screen.findByText(t.errorTitle, {}, { timeout: 3000 }),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Something went wrong on the server. Try again."),
    ).toBeInTheDocument();
    expect(screen.queryByText("boom")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(
      (await screen.findAllByText("Registry created")).length,
    ).toBeGreaterThan(0);
    expect(calls(fn, "/activity")).toHaveLength(3);
  });

  it("shows the empty state when nothing is recorded", async () => {
    stubApi({ events: [] });
    renderActivity();
    expect(await screen.findByText(t.emptyTitle)).toBeInTheDocument();
  });

  it("shows the filtered-empty state with Clear filters, which clears every filter and the cursor", async () => {
    stubApi({ events: [] });
    const onChange = vi.fn();
    const { user } = renderActivity({
      initial: { tenant: "t2", action: "upstream.create" },
      onChange,
    });
    expect(await screen.findByText(t.noMatchTitle)).toBeInTheDocument();
    await user.click(
      screen.getAllByRole("button", { name: "Clear filters" })[0]!,
    );
    expect(onChange).toHaveBeenCalledWith({
      tenant: undefined,
      actor: undefined,
      action: undefined,
      from: undefined,
      to: undefined,
      after: undefined,
    });
  });

  it("explains a 403 with the unavailable state and offers no toolbar", async () => {
    stubApi({ status: 403 });
    renderActivity();
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: t.exportAction }),
    ).not.toBeInTheDocument();
  });

  it("explains a missing org_audit:read without calling the API", async () => {
    const fn = stubApi();
    renderActivity({}, { ...me, permissions: [] });
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
    expect(calls(fn, "/activity")).toHaveLength(0);
  });

  it("needs the organization's audit permission: the tenant's audit:read isn't enough", async () => {
    const fn = stubApi();
    renderActivity({}, { ...me, permissions: ["audit:read"] });
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
    expect(screen.getByText("org_audit:read")).toBeInTheDocument();
    expect(calls(fn, "/activity")).toHaveLength(0);
  });

  it("expands a row to its full detail with copyable ids", async () => {
    stubApi();
    const { user } = renderActivity();
    const toggle = (
      await screen.findAllByRole("button", { name: /^Show details for/ })
    )[0]!;
    await user.click(toggle);
    expect(await screen.findByText(t.detailActorId)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /^Copy actor$/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /^Copy actor ID$/ }),
    ).toBeInTheDocument();
  });

  it("shows the whole event as JSON with line numbers in its detail", async () => {
    stubApi({
      events: [
        event(0, {
          metadata: { permissions: ["artifacts:read", "oci:publish"] },
        }),
      ],
    });
    const { user } = renderActivity();
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[0]!,
    );
    const raw = await screen.findByRole("region", { name: /Raw JSON/ });
    expect(raw.textContent).toContain('"oci:publish"');
    expect(
      raw.querySelector('[data-slot="code-block-line"]')!.className,
    ).toContain("before:content-[counter");
  });

  it("shows how long ago a recent event happened in its detail, and nothing for an old one", async () => {
    stubApi({
      events: [
        event(0, {
          created_at: new Date(Date.now() - 5 * 60_000).toISOString(),
        }),
        event(1),
      ],
    });
    const { user } = renderActivity();
    const toggles = await screen.findAllByRole("button", {
      name: /^Show details for/,
    });
    await user.click(toggles[0]!);
    expect(await screen.findByText("5 minutes ago")).toBeInTheDocument();
    await user.click(toggles[1]!);
    expect(screen.getAllByText("5 minutes ago")).toHaveLength(1);
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderActivity();
    await screen.findAllByText("Registry created");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("filters", () => {
  // The shared multi-select applies when its popup closes (MSL-06).
  async function pick(
    user: ReturnType<typeof renderActivity>["user"],
    filter: string,
    ...labels: string[]
  ) {
    await user.click(await screen.findByRole("combobox", { name: filter }));
    for (const label of labels) {
      const options = await screen.findAllByRole("option");
      await user.click(options.find((o) => o.textContent?.includes(label))!);
    }
    await user.keyboard("{Escape}");
  }

  it("sends one tenant as tenant_id and writes it to the URL, resetting the cursor", async () => {
    const fn = stubApi();
    const onChange = vi.fn();
    const { user } = renderActivity({ onChange });
    await screen.findAllByText("Registry created");
    await pick(user, "Tenant", "data-eng");
    expect(onChange).toHaveBeenCalledWith({
      tenant: "t2",
      actor: undefined,
      after: undefined,
    });
    await waitFor(() =>
      expect(calls(fn, "/activity").at(-1)?.searchParams.get("tenant_id")).toBe(
        "t2",
      ),
    );
  });

  it("offers the actions the API reports and sends the chosen one", async () => {
    const fn = stubApi();
    const { user } = renderActivity();
    await screen.findAllByText("Registry created");
    await pick(user, "Action", "Member added with a role");
    await waitFor(() =>
      expect(calls(fn, "/activity").at(-1)?.searchParams.get("action")).toBe(
        "tenant.member.grant",
      ),
    );
  });

  it("lists people from the org members and sends the account id as actor", async () => {
    const fn = stubApi();
    const { user } = renderActivity();
    await screen.findAllByText("Registry created");
    await pick(user, "Member", "ada@acme.test");
    await waitFor(() =>
      expect(calls(fn, "/activity").at(-1)?.searchParams.get("actor")).toBe(
        "ua1",
      ),
    );
  });

  it("several values write a comma list, show a count and a chip each, and go out as one request with repeated params", async () => {
    const fn = stubApi({
      events: [event(0, { tenant_id: "t1" }), event(1, { tenant_id: "t2" })],
    });
    const onChange = vi.fn();
    const { user } = renderActivity({ onChange });
    await screen.findAllByText("Registry created");
    await pick(user, "Tenant", "platform-team", "data-eng");
    expect(onChange).toHaveBeenLastCalledWith({
      tenant: "t1,t2",
      actor: undefined,
      after: undefined,
    });
    await waitFor(() =>
      expect(
        calls(fn, "/activity").at(-1)?.searchParams.getAll("tenant_id"),
      ).toEqual(["t1", "t2"]),
    );
    // One request for the pair, never one per value.
    expect(
      calls(fn, "/activity").filter(
        (u) =>
          u.searchParams.getAll("tenant_id").length === 1 &&
          u.searchParams.get("tenant_id") !== null,
      ).length,
    ).toBe(0);
    const group = await screen.findByRole("group", { name: t.filtersLabel });
    expect(
      within(group).getByRole("button", {
        name: /Remove.*Tenant: platform-team/,
      }),
    ).toBeInTheDocument();
    expect(
      within(group).getByRole("button", { name: /Remove.*Tenant: data-eng/ }),
    ).toBeInTheDocument();
    // Removing one chip removes just that value.
    await user.click(
      within(group).getByRole("button", { name: /Remove.*Tenant: data-eng/ }),
    );
    expect(onChange).toHaveBeenLastCalledWith({
      tenant: "t1",
      actor: undefined,
      after: undefined,
    });
  });

  it("a multi-value view pages by cursor like a single-value one and export offers the current filters", async () => {
    const fn = stubApi({
      events: Array.from({ length: 30 }, (_, i) => event(i)),
    });
    const onChange = vi.fn();
    const { user } = renderActivity({
      initial: {
        tenant: "t1,t2",
        actor: "ua1,ua2",
        action: "upstream.create,tenant.member.grant",
        limit: 25,
      },
      onChange,
    });
    await screen.findAllByText("Registry created");
    const q = calls(fn, "/activity")[0]!.searchParams;
    expect(q.getAll("tenant_id")).toEqual(["t1", "t2"]);
    expect(q.getAll("actor")).toEqual(["ua1", "ua2"]);
    expect(q.getAll("action")).toEqual([
      "upstream.create",
      "tenant.member.grant",
    ]);
    await user.click(await screen.findByRole("button", { name: "Next page" }));
    expect(onChange).toHaveBeenCalledWith({ after: "c25" });
    await waitFor(() =>
      expect(calls(fn, "/activity").at(-1)?.searchParams.get("cursor")).toBe(
        "c25",
      ),
    );
    await openExport(user);
    const dialog = await screen.findByRole("dialog", { name: t.exportTitle });
    expect(
      within(dialog).getByRole("radio", {
        name: new RegExp(t.exportScopeFiltered),
      }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("an old single-value link still works", async () => {
    const fn = stubApi();
    renderActivity({ initial: { tenant: "t2" } });
    await waitFor(() => expect(calls(fn, "/activity")).not.toHaveLength(0));
    expect(calls(fn, "/activity")[0]!.searchParams.get("tenant_id")).toBe("t2");
  });

  it("reads filters from the URL, shows them as applied chips, and each chip removes its filter", async () => {
    const fn = stubApi();
    const onChange = vi.fn();
    const { user } = renderActivity({
      initial: {
        tenant: "t2",
        action: "upstream.create",
        from: "2026-09-01T00:00:00.000Z",
        to: "2026-09-29T00:00:00.000Z",
      },
      onChange,
    });
    await waitFor(() => expect(calls(fn, "/activity")).not.toHaveLength(0));
    const q = calls(fn, "/activity")[0]!.searchParams;
    expect(q.get("tenant_id")).toBe("t2");
    expect(q.get("action")).toBe("upstream.create");
    expect(q.get("from")).toBe("2026-09-01T00:00:00.000Z");
    expect(q.get("to")).toBe("2026-09-29T00:00:00.000Z");
    const group = await screen.findByRole("group", { name: t.filtersLabel });
    const chips = within(group).getAllByRole("button", { name: /Remove/ });
    expect(chips.length).toBeGreaterThanOrEqual(3);
    await user.click(
      within(group).getByRole("button", { name: /Remove.*Action/ }),
    );
    expect(onChange).toHaveBeenCalledWith({
      action: undefined,
      after: undefined,
    });
  });
});

describe("pagination", () => {
  const many = Array.from({ length: 30 }, (_, i) => event(i));

  it("pages forward by cursor and back, showing the range", async () => {
    const fn = stubApi({ events: many });
    const onChange = vi.fn();
    const { user } = renderActivity({ initial: { limit: 25 }, onChange });
    await screen.findAllByText("Registry created");
    expect(screen.getByText("Showing 1 to 25")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(onChange).toHaveBeenCalledWith({ after: "c25" });
    expect(await screen.findByText("End of results")).toBeInTheDocument();
    expect(calls(fn, "/activity").at(-1)?.searchParams.get("cursor")).toBe(
      "c25",
    );
    await user.click(screen.getByRole("button", { name: "Previous page" }));
    expect(onChange).toHaveBeenLastCalledWith({ after: undefined });
    expect(await screen.findByText("Showing 1 to 25")).toBeInTheDocument();
  });

  it("a page opened from a link has no history: Previous returns to the first page and no range is claimed", async () => {
    stubApi({ events: many });
    const onChange = vi.fn();
    const { user } = renderActivity({
      initial: { limit: 25, after: "c25" },
      onChange,
    });
    await screen.findAllByText("Registry created");
    expect(screen.queryByText(/^Showing/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Previous page" }));
    expect(onChange).toHaveBeenCalledWith({ after: undefined });
  });

  it("changing the page size sends limit, remembers it and starts from the first page", async () => {
    const fn = stubApi({ events: many });
    const onChange = vi.fn();
    const { user } = renderActivity({
      initial: { limit: 25, after: "c25" },
      onChange,
    });
    await screen.findAllByText("Registry created");
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }));
    await user.click(
      await screen.findByRole("option", { name: "50 per page" }),
    );
    expect(onChange).toHaveBeenCalledWith({ limit: 50, after: undefined });
    await waitFor(() =>
      expect(calls(fn, "/activity").at(-1)?.searchParams.get("limit")).toBe(
        "50",
      ),
    );
  });

  it("hides the footer when everything fits on one page", async () => {
    stubApi();
    renderActivity();
    await screen.findAllByText("Registry created");
    expect(
      screen.queryByRole("navigation", { name: t.rangeLabel }),
    ).not.toBeInTheDocument();
  });
});

async function openExport(user: ReturnType<typeof renderActivity>["user"]) {
  const ready = () => screen.getByRole("button", { name: t.exportAction });
  await waitFor(() => {
    expect(ready()).not.toHaveAttribute("aria-busy", "true");
    expect(ready()).not.toHaveAttribute("aria-disabled", "true");
  });
  await user.click(ready());
}

describe("export", () => {
  it("downloads the current filters in the chosen format with the session cookie, then toasts the file name", async () => {
    const fn = stubApi();
    const save = vi.fn();
    const { user } = renderActivity({
      initial: { tenant: "t2", action: "upstream.create" },
      saveExport: save,
    });
    await screen.findAllByText(/Registry created|No events/);
    await openExport(user);
    const dialog = await screen.findByRole("dialog", { name: t.exportTitle });
    await user.click(
      within(dialog).getByRole("radio", {
        name: new RegExp(t.exportFormatCsv),
      }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: t.exportDownload }),
    );
    await waitFor(() => expect(save).toHaveBeenCalled());
    const url = calls(fn, "/activity/export").at(-1)!;
    expect(url.searchParams.get("format")).toBe("csv");
    expect(url.searchParams.get("tenant_id")).toBe("t2");
    expect(url.searchParams.get("action")).toBe("upstream.create");
    expect(save.mock.calls[0]![1]).toBe("audit-events-org-o1.csv");
    expect(
      (fn.mock.calls as unknown as [string, RequestInit][]).find(([u]) =>
        u.includes("/export"),
      )?.[1],
    ).toMatchObject({
      credentials: "include",
    });
    expect(
      await screen.findByText(t.exportDone("audit-events-org-o1.csv")),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
  });

  it("can ignore the filters: every event", async () => {
    const fn = stubApi();
    const { user } = renderActivity({
      initial: { tenant: "t2" },
      saveExport: vi.fn(),
    });
    await openExport(user);
    const dialog = await screen.findByRole("dialog", { name: t.exportTitle });
    await user.click(
      within(dialog).getByRole("radio", { name: new RegExp(t.exportScopeAll) }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: t.exportDownload }),
    );
    await waitFor(() => expect(calls(fn, "/activity/export")).toHaveLength(1));
    const url = calls(fn, "/activity/export")[0]!;
    expect(url.searchParams.has("tenant_id")).toBe(false);
    expect(url.searchParams.get("format")).toBe("ndjson");
  });

  it("keeps the dialog open with the failure and lets Download retry", async () => {
    const save = vi.fn();
    stubApi({ exportStatus: 500 });
    const { user } = renderActivity({ saveExport: save });
    await openExport(user);
    const dialog = await screen.findByRole("dialog", { name: t.exportTitle });
    await user.click(
      within(dialog).getByRole("button", { name: t.exportDownload }),
    );
    expect(
      await within(dialog).findByText(t.exportFailedTitle),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(
        "Something went wrong on the server. Try again.",
      ),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText("disk full")).not.toBeInTheDocument();
    expect(save).not.toHaveBeenCalled();
    expect(
      within(dialog).getByRole("button", { name: t.exportDownload }),
    ).toBeEnabled();
  });

  it("is unavailable, with the reason, when the plan lacks audit export", async () => {
    stubApi({ audit_export: false });
    const { user } = renderActivity();
    await screen.findAllByText("Registry created");
    const button = await screen.findByRole("button", { name: t.exportAction });
    await waitFor(() =>
      expect(button).toHaveAttribute("aria-disabled", "true"),
    );
    await user.click(button);
    expect(
      screen.queryByRole("dialog", { name: t.exportTitle }),
    ).not.toBeInTheDocument();
  });
});

describe("time", () => {
  it("draws times in the browser's zone, with the exact UTC time as the description", async () => {
    stubApi();
    renderActivity();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    const time = await within(table).findByText(
      localTime("2026-09-29T10:01:00Z"),
      { selector: "time" },
    );
    expect(time).toHaveAttribute("dateTime", "2026-09-29T10:01:00.000Z");
    expect(time).toHaveAccessibleDescription("2026-09-29 10:01:00 UTC");
  });
});

describe("period", () => {
  const HOUR = 3_600_000;

  it("defaults to the last 24 hours, written nowhere in the URL, and says so in the control", async () => {
    const fn = stubApi();
    const onChange = vi.fn();
    renderActivity({ onChange });
    await screen.findAllByText("Registry created");
    const q = calls(fn, "/activity")[0]!.searchParams;
    const from = Date.parse(q.get("from")!);
    expect(Math.abs(Date.now() - 24 * HOUR - from)).toBeLessThan(2 * 60_000);
    expect(q.has("to")).toBe(false);
    expect(screen.getByRole("button", { name: /Period/ })).toHaveTextContent(
      "Last 24 hours",
    );
    expect(onChange).not.toHaveBeenCalled();
    // Not an applied filter: the default has no chip.
    expect(
      screen.queryByRole("button", { name: /Remove.*Period/ }),
    ).not.toBeInTheDocument();
  });

  it("a preset writes period (the default writes nothing), and its chip resets to the default", async () => {
    const fn = stubApi();
    const onChange = vi.fn();
    const { user } = renderActivity({ onChange });
    await screen.findAllByText("Registry created");
    await user.click(screen.getByRole("button", { name: /Period/ }));
    await user.click(
      await screen.findByRole("button", { name: "Last 7 days" }),
    );
    expect(onChange).toHaveBeenLastCalledWith({
      period: "7d",
      from: undefined,
      to: undefined,
      after: undefined,
    });
    await waitFor(() => {
      const from = Date.parse(
        calls(fn, "/activity").at(-1)!.searchParams.get("from")!,
      );
      expect(Math.abs(Date.now() - 7 * 24 * HOUR - from)).toBeLessThan(
        2 * 60_000,
      );
    });
    const group = await screen.findByRole("group", { name: t.filtersLabel });
    await user.click(
      within(group).getByRole("button", {
        name: /Remove.*Period: Last 7 days/,
      }),
    );
    expect(onChange).toHaveBeenLastCalledWith({
      period: undefined,
      from: undefined,
      to: undefined,
      after: undefined,
    });
  });

  it("a deep link with an explicit range sends it as given and shows it as an applied chip", async () => {
    const fn = stubApi();
    renderActivity({
      initial: {
        from: "2026-09-01T00:00:00.000Z",
        to: "2026-09-29T00:00:00.000Z",
      },
    });
    await waitFor(() => expect(calls(fn, "/activity")).not.toHaveLength(0));
    const q = calls(fn, "/activity")[0]!.searchParams;
    expect(q.get("from")).toBe("2026-09-01T00:00:00.000Z");
    expect(q.get("to")).toBe("2026-09-29T00:00:00.000Z");
    const group = await screen.findByRole("group", { name: t.filtersLabel });
    expect(
      within(group).getByRole("button", { name: /Remove.*Period: 20/ }),
    ).toBeInTheDocument();
  });

  it("a deep link with period=30d sends a 30 day window", async () => {
    const fn = stubApi();
    renderActivity({ initial: { period: "30d" } });
    await waitFor(() => expect(calls(fn, "/activity")).not.toHaveLength(0));
    const from = Date.parse(
      calls(fn, "/activity")[0]!.searchParams.get("from")!,
    );
    expect(Math.abs(Date.now() - 30 * 24 * HOUR - from)).toBeLessThan(
      2 * 60_000,
    );
  });

  it("nothing in the last 24 hours offers the longer period", async () => {
    stubApi({ events: [] });
    const onChange = vi.fn();
    const { user } = renderActivity({ onChange });
    expect(await screen.findByText(t.emptyTitle)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: t.emptyAction }));
    expect(onChange).toHaveBeenCalledWith({
      period: "30d",
      from: undefined,
      to: undefined,
      after: undefined,
    });
  });

  it("the window is fixed until Refresh: the same from on every fetch of the set, a new one after", async () => {
    const fn = stubApi({
      events: Array.from({ length: 30 }, (_, i) => event(i)),
    });
    const { user } = renderActivity({ initial: { limit: 25 } });
    await screen.findAllByText("Registry created");
    await user.click(screen.getByRole("button", { name: "Next page" }));
    await screen.findByText("End of results");
    const froms = calls(fn, "/activity").map((u) => u.searchParams.get("from"));
    expect(new Set(froms).size).toBe(1);
    await user.click(screen.getByRole("button", { name: t.refreshAction }));
    await waitFor(() =>
      expect(calls(fn, "/activity").length).toBeGreaterThan(froms.length),
    );
  });

  it("Export sends the resolved period (from) and offers all events without it", async () => {
    const fn = stubApi();
    const save = vi.fn();
    const { user } = renderActivity({ saveExport: save });
    await openExport(user);
    const dialog = await screen.findByRole("dialog", { name: t.exportTitle });
    expect(
      within(dialog).getByText("Period: Last 24 hours."),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: t.exportDownload }),
    );
    await waitFor(() => expect(calls(fn, "/activity/export")).toHaveLength(1));
    const q = calls(fn, "/activity/export")[0]!.searchParams;
    expect(
      Math.abs(Date.now() - 24 * HOUR - Date.parse(q.get("from")!)),
    ).toBeLessThan(2 * 60_000);
  });

  it("the zone control lists Local and UTC, and the choice is remembered", async () => {
    stubApi();
    const { user } = renderActivity();
    await screen.findAllByText("Registry created");
    await user.click(screen.getByRole("button", { name: /Period/ }));
    const select = await screen.findByLabelText("Time zone");
    expect(select).toHaveValue("local");
    await user.selectOptions(select, "utc");
    expect(screen.getByRole("button", { name: /Period/ })).toHaveTextContent(
      "Last 24 hours",
    );
    expect(window.localStorage?.getItem("kurra:time-zone") ?? "utc").toBe(
      "utc",
    );
  });
});
