import { i18n } from "@lingui/core";
import { beforeAll, describe, expect, it } from "vitest";

import type { OrgActivityEvent } from "../../lib/types-activity";
import { actionOptions, actorNames, userOptions } from "./filter-options";
import { formatAuditAction } from "./format";
import { actorText, toRows } from "./rows";

// Event names are resolved through the active language, so one has to be active.
beforeAll(() => {
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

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

describe("actors", () => {
  const words = {
    systemActor: "System",
    operatorActor: "Deployment configuration",
    principalActor: (name: string) => `Service principal ${name}`,
    principalViaCi: (p: string, ci: string) => `${p}, run by ${ci}`,
  };
  const text = (
    extra: Partial<OrgActivityEvent>,
    principals = new Map<string, string>(),
  ) => {
    const [row] = toRows(
      [ev(extra)],
      new Map([["u1", "ada@x.test"]]),
      new Map(),
      principals,
    );
    return row ? actorText(row, words) : "";
  };
  const SP = "1a2b3c4d-0000-4000-8000-000000000001";

  it("names a person by email, an unknown one by id, and nobody as System", () => {
    expect(text({})).toBe("ada@x.test");
    expect(text({ actor: "u9" })).toBe("u9");
    expect(text({ actor: "" })).toBe("System");
  });

  it("names the deployment's configuration", () => {
    expect(text({ actor: "operator:config", action: "osv.sync.enable" })).toBe(
      "Deployment configuration",
    );
  });

  it("names a service principal by name when known, else by the start of its id", () => {
    expect(
      text({ actor: `service_principal:${SP}` }, new Map([[SP, "deploy"]])),
    ).toBe("Service principal deploy");
    expect(text({ actor: `service_principal:${SP}` })).toBe(
      "Service principal 1a2b3c4d",
    );
  });

  it("adds the CI actor of a workload identity exchange, from the metadata", () => {
    expect(
      text(
        {
          actor: `service_principal:${SP}`,
          action: "workload_identity.exchange.success",
          metadata: { ci_actor: "octocat" },
        },
        new Map([[SP, "deploy"]]),
      ),
    ).toBe("Service principal deploy, run by octocat");
    // An event without metadata names only the principal.
    expect(
      text({
        actor: `service_principal:${SP}`,
        action: "workload_identity.exchange.success",
      }),
    ).toBe("Service principal 1a2b3c4d");
    // Another action of a principal never shows a CI actor.
    expect(
      text({
        actor: `service_principal:${SP}`,
        action: "hosted.publish",
        metadata: { ci_actor: "octocat" },
      }),
    ).toBe("Service principal 1a2b3c4d");
  });
});

describe("formatAuditAction", () => {
  it("names the service principal, download, advisory sync and refused trust policy events", () => {
    expect(formatAuditAction("service_principal.create")).toBe(
      "Service principal created",
    );
    expect(formatAuditAction("service_principal.update")).toBe(
      "Service principal updated",
    );
    expect(formatAuditAction("service_principal.delete")).toBe(
      "Service principal deleted",
    );
    expect(formatAuditAction("artifact.download")).toBe(
      "Package download link created",
    );
    expect(formatAuditAction("artifact.age_blocked")).toBe(
      "Download refused: below the minimum release age",
    );
    expect(formatAuditAction("artifact.attestation_blocked")).toBe(
      "Download refused: build attestation failed",
    );
    expect(formatAuditAction("artifact.exception.attestation")).toBe(
      "Build-attestation exception added",
    );
    expect(formatAuditAction("artifact.signature_blocked")).toBe(
      "Download refused: upstream verification failed",
    );
    expect(formatAuditAction("artifact.exception.signature")).toBe(
      "Upstream-verification exception added",
    );
    expect(formatAuditAction("osv.sync.enable")).toBe(
      "Advisory sync turned on",
    );
    expect(formatAuditAction("osv.sync.disable")).toBe(
      "Advisory sync turned off",
    );
    expect(
      formatAuditAction("workload_identity.trust_policy.create_refused"),
    ).toBe("Workload identity trust policy refused");
  });

  it("names the actions Kurra records in plain words", () => {
    expect(formatAuditAction("tenant.member.grant")).toBe(
      "Member added with a role",
    );
    expect(formatAuditAction("tenant.role.create")).toBe("Role created");
    expect(formatAuditAction("registry.delete")).toBe("Registry removed");
    expect(formatAuditAction("registry.purge")).toBe("Registry purged");
    expect(formatAuditAction("registry.hostname_change")).toBe(
      "Registry hostname changed",
    );
    expect(formatAuditAction("registry.hostname_release")).toBe(
      "Registry hostname released",
    );
    expect(formatAuditAction("registry.hostname_verify_failed")).toBe(
      "Registry hostname DNS failing",
    );
    expect(formatAuditAction("token.revoke")).toBe("Token revoked");
    expect(formatAuditAction("artifact.governance_clear")).toBe(
      "Manual decision cleared",
    );
  });

  it("shows an action it has no name for as the code", () => {
    expect(formatAuditAction("org_settings.update")).toBe(
      "org_settings.update",
    );
  });
});

describe("filter options", () => {
  const members = [
    {
      email: "a@x.test",
      tenants: [
        { tenant_id: "t1", tenant_name: "one", user_id: "ua1" },
        { tenant_id: "t2", tenant_name: "two", user_id: "ua2" },
      ],
    },
    {
      email: "b@x.test",
      tenants: [{ tenant_id: "t2", tenant_name: "two", user_id: "ub2" }],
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
    expect(actionOptions(["token.create"], [])[0]).toMatchObject({
      label: "Token created",
      keywords: "token.create",
    });
  });
});
