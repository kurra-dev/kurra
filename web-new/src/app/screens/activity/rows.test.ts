import { describe, expect, it } from "vitest";

import type { OrgActivityEvent } from "../../lib/types-activity";
import { actionOptions, actorNames, userOptions } from "./filter-options";
import { formatAuditAction } from "./format";
import { toRows } from "./rows";

const ev = (extra: Partial<OrgActivityEvent> = {}): OrgActivityEvent => ({
  actor: "u1",
  action: "upstream.create",
  created_at: "2026-09-29T10:00:00Z",
  ...extra,
});

describe("toRows", () => {
  it("gives identical events distinct, stable ids", () => {
    const rows = toRows(
      [ev(), ev(), ev({ action: "x" })],
      new Map(),
      new Map(),
    );
    expect(new Set(rows.map((r) => r.id)).size).toBe(3);
    expect(toRows([ev(), ev()], new Map(), new Map()).map((r) => r.id)).toEqual(
      rows.slice(0, 2).map((r) => r.id),
    );
  });

  it("names the actor and tenant when known", () => {
    const [row] = toRows(
      [ev({ tenant_id: "t1" })],
      new Map([["u1", "ada@x.test"]]),
      new Map([["t1", "platform"]]),
    );
    expect(row?.actorName).toBe("ada@x.test");
    expect(row?.tenantName).toBe("platform");
  });
});

describe("formatAuditAction", () => {
  it("humanizes dot and underscore namespaces", () => {
    expect(formatAuditAction("tenant.member.grant")).toBe(
      "Tenant member grant",
    );
    expect(formatAuditAction("tenant.role.create")).toBe("Tenant role create");
    expect(formatAuditAction("tenant.role.update")).toBe("Tenant role update");
    expect(formatAuditAction("tenant.role.delete")).toBe("Tenant role delete");
    expect(formatAuditAction("org_settings.update")).toBe(
      "Org settings update",
    );
  });
});

describe("filter options", () => {
  const members = [
    {
      email: "a@x.test",
      tenants: [
        { tenant_id: "t1", tenant_name: "one", user_id: "ua1", role: "" },
        { tenant_id: "t2", tenant_name: "two", user_id: "ua2", role: "" },
      ],
    },
    {
      email: "b@x.test",
      tenants: [
        { tenant_id: "t2", tenant_name: "two", user_id: "ub2", role: "" },
      ],
    },
  ];

  it("picks each person's first account without a tenant, and that tenant's account with one", () => {
    expect(userOptions(members, []).map((o) => o.value)).toEqual([
      "ua1",
      "ub2",
    ]);
    expect(userOptions(members, ["t2"]).map((o) => o.value)).toEqual([
      "ua2",
      "ub2",
    ]);
    expect(userOptions(members, ["t1"]).map((o) => o.value)).toEqual(["ua1"]);
  });

  it("names an actor from any of a person's accounts", () => {
    expect(actorNames(members).get("ua2")).toBe("a@x.test");
  });

  it("keeps a selected action that the scope no longer lists", () => {
    expect(actionOptions(["a.b"], ["gone.x"]).map((o) => o.value)).toEqual([
      "gone.x",
      "a.b",
    ]);
    expect(actionOptions(["a.b"], [])[0]).toMatchObject({
      label: "A b",
      keywords: "a.b",
    });
  });
});
