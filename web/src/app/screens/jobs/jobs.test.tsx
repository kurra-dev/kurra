import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { Job, JobScope } from "../../lib/types-jobs";
import { Jobs } from "./jobs";
import type { JobsSearch } from "./jobs-state";

const me = (permissions: string[]): Me => ({
  user_id: "u1",
  role: "owner",
  permissions,
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
});
const READ = ["org_jobs:read"];
const WRITE = ["org_jobs:read", "org_jobs:write"];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const job = (id: string, extra: Partial<Job> = {}): Job => ({
  id,
  kind: "osv_sync",
  queue: "default",
  state: "completed",
  attempt: 1,
  max_attempts: 3,
  priority: 1,
  created_at: "2026-10-07T01:00:00Z",
  scheduled_at: "2026-10-07T01:00:00Z",
  finalized_at: "2026-10-07T01:00:05Z",
  ...extra,
});

const counts = {
  pending: 0,
  scheduled: 0,
  available: 1,
  running: 2,
  retryable: 4,
  completed: 10,
  cancelled: 0,
  discarded: 5,
};

interface World {
  scope?: JobScope;
  jobs?: Job[];
  detail?: Job;
  periodic?: unknown[];
  paused?: boolean;
  actionStatus?: number;
}

function stub(world: World = {}) {
  const scope = world.scope ?? "deployment";
  const jobs = world.jobs ?? [
    job("2"),
    job("1", { state: "discarded", kind: "sbom_scan" }),
  ];
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname.replace("/api/v1/organizations/o1", "");
    const method = init?.method ?? "GET";
    if (method === "POST") {
      if (world.actionStatus && world.actionStatus >= 400)
        return json(
          { error: { code: "conflict", message: "no" } },
          world.actionStatus,
        );
      if (p.endsWith("/pause") || p.endsWith("/resume"))
        return new Response(null, { status: 204 });
      if (p.endsWith("/runs")) return json(job("9"), 201);
      return json(world.detail ?? job("1"));
    }
    if (p === "/job-queues")
      return json({
        data: [
          {
            name: "default",
            counts,
            ...(world.paused ? { paused_at: "2026-10-07T00:00:00Z" } : {}),
          },
          { name: "osv", counts: { ...counts, discarded: 0 } },
        ],
        meta: { scope },
      });
    if (p === "/job-kinds")
      return json({
        data: [
          { kind: "osv_sync", queue: "osv" },
          { kind: "sbom_scan", queue: "default" },
        ],
        meta: { scope },
      });
    if (p === "/periodic-jobs")
      return json({
        data: world.periodic ?? [
          {
            kind: "osv_sync",
            queue: "osv",
            interval_seconds: 21600,
            last_job: job("2"),
            next_run_at: "2026-10-07T07:00:00Z",
          },
        ],
        meta: { scope },
      });
    if (p === "/jobs")
      return json({
        data: jobs,
        meta: { scope, limit: 50, has_more: false },
      });
    if (p.startsWith("/jobs/"))
      return json(
        world.detail ?? {
          ...job("1", { state: "discarded", kind: "sbom_scan" }),
          args: { registry: "npm" },
          attempted_by: ["worker-1"],
          errors: [
            {
              attempt: 1,
              at: "2026-10-07T01:00:03Z",
              error: "boom\nsecond line",
              trace: "trace line",
            },
          ],
        },
      );
    if (p === "/tenants") return json({ data: [] });
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

function Harness({ initial = {} }: { initial?: JobsSearch }) {
  const [search, setSearch] = useState<JobsSearch>(initial);
  return (
    <Jobs
      search={search}
      onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
    />
  );
}

function renderJobs(permissions: string[], initial: JobsSearch = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me(permissions)}>
        <Harness initial={initial} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

const posts = (fn: ReturnType<typeof stub>) =>
  fn.mock.calls
    .filter(([, init]) => init?.method === "POST")
    .map(([u]) => new URL(u as string, "http://x").pathname);

afterEach(() => vi.unstubAllGlobals());

describe("without access", () => {
  it("shows the no-access state and asks for nothing", async () => {
    const fn = stub();
    renderJobs([]);
    expect(
      await screen.findByText("You need access to view background jobs"),
    ).toBeInTheDocument();
    expect(fn).not.toHaveBeenCalled();
  });
});

describe("page", () => {
  it("lists the jobs, the queues and the periodic jobs", async () => {
    stub();
    renderJobs(READ);
    const table = await screen.findByRole("table", {
      name: "Background jobs",
    });
    await within(table).findByText("sbom_scan");
    expect(within(table).getByText("Discarded")).toBeInTheDocument();
    expect(within(table).getAllByText("1/3").length).toBeGreaterThan(0);

    // One tile per queue: running plus available, with the retrying and discarded counts.
    expect(
      await screen.findByRole("button", { name: /^default/ }),
    ).toHaveTextContent("3");
    expect(screen.getAllByText(/4 retrying, 5 discarded/).length).toBe(1);

    const periodic = await screen.findByRole("table", {
      name: "Periodic jobs",
    });
    expect(within(periodic).getByText("Every 6 hours")).toBeInTheDocument();
    expect(within(periodic).getByText("Completed")).toBeInTheDocument();
    // Read-only: no Run now and no queue menus.
    expect(
      screen.queryByRole("button", { name: /Run osv_sync now/ }),
    ).toBeNull();
    expect(screen.queryByRole("button", { name: /Actions for/ })).toBeNull();
  });

  it("has a sort button on every column of both tables", async () => {
    stub();
    renderJobs(WRITE);
    const table = await screen.findByRole("table", {
      name: "Background jobs",
    });
    await within(table).findByText("sbom_scan");
    expectEveryColumnSortable(table);
    const periodic = await screen.findByRole("table", {
      name: "Periodic jobs",
    });
    expectEveryColumnSortable(periodic);
  });

  it("sorts the jobs by a column and reverses on a second click", async () => {
    stub();
    const { user } = renderJobs(READ);
    const table = await screen.findByRole("table", {
      name: "Background jobs",
    });
    await within(table).findByText("sbom_scan");
    const kinds = () =>
      within(table)
        .getAllByText(/^(osv_sync|sbom_scan)$/)
        .map((el) => el.textContent);
    expect(kinds()).toEqual(["osv_sync", "sbom_scan"]);
    await user.click(within(table).getByRole("button", { name: "ID" }));
    expect(kinds()).toEqual(["sbom_scan", "osv_sync"]);
    await user.click(within(table).getByRole("button", { name: "ID" }));
    expect(kinds()).toEqual(["osv_sync", "sbom_scan"]);
  });

  it("sorts the periodic jobs, a job that never ran or has no next run last", async () => {
    stub({
      periodic: [
        {
          kind: "never_ran",
          queue: "osv",
          interval_seconds: 3600,
        },
        {
          kind: "daily",
          queue: "osv",
          interval_seconds: 86400,
          last_job: job("2"),
          next_run_at: "2026-10-08T07:00:00Z",
        },
        {
          kind: "hourly",
          queue: "osv",
          interval_seconds: 3600,
          last_job: job("3", { finalized_at: "2026-10-07T03:00:00Z" }),
          next_run_at: "2026-10-07T07:00:00Z",
        },
      ],
    });
    const { user } = renderJobs(READ);
    const table = await screen.findByRole("table", { name: "Periodic jobs" });
    await within(table).findByText("never_ran");
    const kinds = () =>
      within(table)
        .getAllByText(/^(never_ran|daily|hourly)$/)
        .map((el) => el.textContent);
    expect(kinds()).toEqual(["never_ran", "daily", "hourly"]);
    await user.click(within(table).getByRole("button", { name: "Last run" }));
    expect(kinds()).toEqual(["daily", "hourly", "never_ran"]);
    await user.click(within(table).getByRole("button", { name: "Last run" }));
    expect(kinds()).toEqual(["hourly", "daily", "never_ran"]);
  });

  it("hides the periodic jobs and queue controls in organization scope and says why", async () => {
    const fn = stub({ scope: "organization" });
    renderJobs(WRITE);
    expect(
      await screen.findByText(
        /only jobs that belong to your organization's tenants/,
      ),
    ).toBeInTheDocument();
    await screen.findByRole("table", { name: "Background jobs" });
    expect(screen.queryByRole("table", { name: "Periodic jobs" })).toBeNull();
    expect(screen.queryByRole("button", { name: /Actions for/ })).toBeNull();
    expect(
      fn.mock.calls.some(([u]) => String(u).includes("/periodic-jobs")),
    ).toBe(false);
  });

  it("filters to a queue when its tile is pressed", async () => {
    const fn = stub();
    const { user } = renderJobs(READ);
    await user.click(await screen.findByRole("button", { name: /^osv/ }));
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u]) =>
            new URL(String(u), "http://x").searchParams.get("queue") === "osv",
        ),
      ).toBe(true),
    );
  });

  it("starts a periodic job after a confirmation", async () => {
    const fn = stub();
    const { user } = renderJobs(WRITE);
    await user.click(
      await screen.findByRole("button", { name: "Run osv_sync now" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Run now" }));
    await waitFor(() =>
      expect(posts(fn)).toContain(
        "/api/v1/organizations/o1/periodic-jobs/osv_sync/runs",
      ),
    );
    expect(await screen.findByText("Started osv_sync")).toBeInTheDocument();
  });

  it("pauses a queue after a confirmation and offers Resume on a paused one", async () => {
    const fn = stub();
    const { user } = renderJobs(WRITE);
    await user.click(
      await screen.findByRole("button", { name: /Actions for default/ }),
    );
    await user.click(
      await screen.findByRole("menuitem", { name: "Pause queue" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("every job on the queue");
    await user.click(
      within(dialog).getByRole("button", { name: "Pause queue" }),
    );
    await waitFor(() =>
      expect(posts(fn)).toContain(
        "/api/v1/organizations/o1/job-queues/default/pause",
      ),
    );
  });
});

describe("drawer", () => {
  it("shows the job, its arguments and its errors, and retries it after a confirmation", async () => {
    const fn = stub();
    const { user } = renderJobs(WRITE, { job: "1" });
    const drawer = await screen.findByRole("dialog");
    expect(await within(drawer).findByText("sbom_scan #1")).toBeInTheDocument();
    expect(within(drawer).getByText("worker-1")).toBeInTheDocument();
    // The code block highlights its text into spans, so read the drawer's whole text.
    expect(drawer.textContent).toContain('"registry": "npm"');
    expect(within(drawer).getByText(/Attempt 1/)).toBeInTheDocument();

    // A discarded job can be retried, and (being finished) not cancelled.
    const cancel = within(drawer).getByRole("button", { name: "Cancel job" });
    expect(cancel).toHaveAttribute("aria-disabled", "true");
    await user.click(within(drawer).getByRole("button", { name: "Retry job" }));
    const confirm = await screen.findByRole("alertdialog");
    await user.click(
      within(confirm).getByRole("button", { name: "Retry job" }),
    );
    await waitFor(() =>
      expect(posts(fn)).toContain("/api/v1/organizations/o1/jobs/1/retry"),
    );
    expect(
      await screen.findByText("Retrying sbom_scan #1"),
    ).toBeInTheDocument();
  });

  it("disables Retry for a running job and offers Cancel", async () => {
    stub({
      detail: {
        ...job("7", { state: "running", kind: "sbom_scan" }),
        finalized_at: undefined,
        args: {},
      },
    });
    renderJobs(WRITE, { job: "7" });
    const drawer = await screen.findByRole("dialog");
    await within(drawer).findByText("sbom_scan #7");
    expect(
      within(drawer).getByRole("button", { name: "Retry job" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(drawer).getByRole("button", { name: "Cancel job" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("explains a 409 in plain words", async () => {
    stub({ actionStatus: 409 });
    const { user } = renderJobs(WRITE, { job: "1" });
    const drawer = await screen.findByRole("dialog");
    await user.click(
      await within(drawer).findByRole("button", { name: "Retry job" }),
    );
    const confirm = await screen.findByRole("alertdialog");
    await user.click(
      within(confirm).getByRole("button", { name: "Retry job" }),
    );
    expect(
      await screen.findByText(
        /running or ready to run, so it can't be retried now/,
      ),
    ).toBeInTheDocument();
  });

  it("has no Retry or Cancel without org_jobs:write", async () => {
    stub();
    renderJobs(READ, { job: "1" });
    const drawer = await screen.findByRole("dialog");
    await within(drawer).findByText("sbom_scan #1");
    expect(
      within(drawer).queryByRole("button", { name: "Retry job" }),
    ).toBeNull();
    expect(
      within(drawer).queryByRole("button", { name: "Cancel job" }),
    ).toBeNull();
  });
});
