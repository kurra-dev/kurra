import { describe, expect, it } from "vitest";

import { APIError } from "../../lib/api";
import type { TrustPolicy } from "../../lib/types-workload-identity";
import {
  appliedFilterCount,
  createInput,
  draftOf,
  draftProblems,
  exchangeUrl,
  isNumericId,
  patternKind,
  patternProblem,
  policyRefusal,
  providerFilter,
  sampleFrom,
  testVerdict,
  updateInput,
  validateWorkloadIdentitySearch,
} from "./workload-identity-model";

const base: TrustPolicy = {
  id: "p1",
  organization_id: "o1",
  provider: "github_actions",
  repository: "my-org/api",
  ref: "refs/heads/main",
  environment: "",
  tenant_id: "t1",
  tenant_name: "platform-team",
  service_principal_id: "sp1",
  service_principal_name: "release",
  service_principal_deleted: false,
  permissions: ["npm:pull", "npm:publish"],
  registry_scope: "all",
  registry_ids: [],
  created_by: "u1",
  created_by_email: "ada@acme.test",
  created_at: "2026-09-01T10:00:00Z",
  repository_id: "",
  repository_owner_id: "",
};

describe("the overlay params", () => {
  it("keeps what it knows and drops the rest", () => {
    expect(
      validateWorkloadIdentitySearch({
        wiPolicy: "p1",
        wiNew: "add",
        wiEdit: "p2",
        wiDelete: "p3",
        wiQ: "api",
        wiProvider: "gitlab_ci,github_actions",
        other: "x",
      }),
    ).toEqual({
      wiPolicy: "p1",
      wiNew: "add",
      wiEdit: "p2",
      wiDelete: "p3",
      wiQ: "api",
      wiProvider: "gitlab_ci,github_actions",
    });
    expect(
      validateWorkloadIdentitySearch({
        wiNew: "yes",
        wiQ: "",
      }),
    ).toEqual({});
  });

  it("splits and counts the filters", () => {
    expect(providerFilter({ wiProvider: "a,b,a" })).toEqual(["a", "b"]);
    expect(providerFilter({})).toEqual([]);
    expect(appliedFilterCount({})).toBe(0);
    expect(appliedFilterCount({ wiQ: " x ", wiProvider: "a" })).toBe(2);
  });
});

describe("patterns", () => {
  it("reads as any, exact or wildcard", () => {
    expect(patternKind("")).toBe("any");
    expect(patternKind("  ")).toBe("any");
    expect(patternKind("my-org/api")).toBe("exact");
    expect(patternKind("my-org/*")).toBe("wildcard");
    expect(patternKind("refs/heads/rel?")).toBe("wildcard");
  });

  it("holds the server's rules", () => {
    expect(patternProblem("repository", "")).toBe("repository-required");
    expect(patternProblem("repository", "*/*")).toBe(
      "repository-only-wildcards",
    );
    expect(patternProblem("repository", "my-org/*")).toBeNull();
    expect(patternProblem("repository", "my org/x")).toBe("spaces");
    expect(patternProblem("ref", "refs/[ab]")).toBe("brackets");
    expect(patternProblem("ref", "a\\b")).toBe("brackets");
    expect(patternProblem("ref", "")).toBeNull();
    expect(patternProblem("ref", "x".repeat(256))).toBe("too-long");
    expect(patternProblem("ref", "x".repeat(255))).toBeNull();
    expect(patternProblem("environment", "prod*")).toBe("environment-wildcard");
    expect(patternProblem("environment", "production")).toBeNull();
  });

  it("accepts numeric ids only", () => {
    expect(isNumericId("")).toBe(true);
    expect(isNumericId("12345")).toBe(true);
    expect(isNumericId("12a")).toBe(false);
    expect(isNumericId("-1")).toBe(false);
    expect(isNumericId("1".repeat(21))).toBe(false);
  });
});

describe("the form's draft", () => {
  it("round-trips a policy", () => {
    expect(draftOf(base)).toEqual({
      provider: "github_actions",
      repository: "my-org/api",
      ref: "refs/heads/main",
      environment: "",
      servicePrincipalId: "sp1",
      permissions: ["npm:publish", "npm:pull"],
      registryScope: "all",
      registryIds: [],
      repositoryId: "",
      repositoryOwnerId: "",
    });
  });

  it("builds the create request with the tenant fixed and registry ids only when selected", () => {
    const draft = {
      ...draftOf(base),
      repository: " my-org/web ",
      registryScope: "all" as const,
      registryIds: ["r1"],
      repositoryId: " 12 ",
    };
    expect(createInput(draft)).toEqual({
      provider: "github_actions",
      repository: "my-org/web",
      ref: "refs/heads/main",
      environment: "",
      service_principal_id: "sp1",
      permissions: ["npm:publish", "npm:pull"],
      registry_scope: "all",
      registry_ids: [],
      repository_id: "12",
    });
    expect(
      createInput({ ...draft, registryScope: "selected" }).registry_ids,
    ).toEqual(["r1"]);
  });

  it("sends only what changed on edit", () => {
    expect(updateInput(base, draftOf(base))).toEqual({});
    expect(updateInput(base, { ...draftOf(base), ref: "main" })).toEqual({
      ref: "main",
    });
    expect(
      updateInput(base, {
        ...draftOf(base),
        permissions: ["npm:pull"],
        servicePrincipalId: "sp2",
        registryScope: "selected",
        registryIds: ["r2", "r1"],
      }),
    ).toEqual({
      permissions: ["npm:pull"],
      service_principal_id: "sp2",
      registry_scope: "selected",
      registry_ids: ["r1", "r2"],
    });
    // Order is not a change.
    expect(
      updateInput(base, {
        ...draftOf(base),
        permissions: ["npm:pull", "npm:publish"],
      }),
    ).toEqual({});
    // An emptied id unbinds.
    const bound = { ...base, repository_id: "5", repository_owner_id: "6" };
    expect(updateInput(bound, { ...draftOf(bound), repositoryId: "" })).toEqual(
      { repository_id: "" },
    );
  });

  it("finds the problems a form can fix", () => {
    const empty = {
      ...draftOf(base),
      repository: "",
      environment: "a*",
      repositoryId: "x",
      servicePrincipalId: "",
      permissions: [],
      registryScope: "selected" as const,
      registryIds: [],
    };
    expect(draftProblems(empty, { environment: true, ids: true })).toEqual({
      repository: "repository-required",
      environment: "environment-wildcard",
      repository_id: "not-numeric",
      service_principal_id: "principal-required",
      permissions: "permissions-required",
      registry_ids: "registries-required",
    });
    // A provider without an environment or ids is not asked about them.
    expect(
      draftProblems(empty, { environment: false, ids: false }).environment,
    ).toBeUndefined();
    expect(
      draftProblems(draftOf(base), { environment: true, ids: true }),
    ).toEqual({});
  });
});

describe("server refusals", () => {
  const refuse = (
    status: number,
    code: string,
    message: string,
    details?: { field: string; message: string }[],
  ) => policyRefusal(new APIError(status, code, message, details));

  it("tells each refusal apart", () => {
    expect(
      refuse(
        403,
        "forbidden",
        "workload identity is not licensed for this organization",
      ),
    ).toEqual({ kind: "licensed" });
    expect(
      refuse(403, "permission_escalation", "no", [
        { field: "permissions", message: "npm:publish" },
        { field: "registry_scope", message: "all" },
      ]),
    ).toEqual({ kind: "escalation", keys: ["npm:publish"], registries: true });
    expect(refuse(403, "forbidden", "insufficient permission")).toEqual({
      kind: "forbidden",
    });
    expect(refuse(404, "not_found", "gone")).toEqual({ kind: "gone" });
    expect(refuse(409, "conflict", "ties")).toEqual({
      kind: "conflict",
      otherTenant: false,
    });
    expect(
      refuse(
        409,
        "conflict",
        "policy ties the specificity of another tenant's policy for overlapping claims",
      ),
    ).toEqual({ kind: "conflict", otherTenant: true });
    expect(
      refuse(422, "validation_error", "role", [
        {
          field: "permissions",
          message: "npm:publish is not granted by the service principal's role",
        },
      ]),
    ).toEqual({ kind: "outside-role", keys: ["npm:publish"] });
    expect(
      refuse(422, "validation_error", "x", [
        {
          field: "permissions",
          message: "users:read is not a registry permission",
        },
      ]),
    ).toEqual({ kind: "not-registry", keys: ["users:read"] });
    expect(
      refuse(422, "validation_error", "x", [
        { field: "repository", message: "must name a repository" },
        { field: "repository", message: "second" },
      ]),
    ).toEqual({
      kind: "fields",
      fields: { repository: "must name a repository" },
    });
    expect(refuse(500, "internal_error", "boom")).toBeNull();
    expect(policyRefusal(new Error("x"))).toBeNull();
  });
});

describe("the dry run", () => {
  it("fills wildcards for a sample", () => {
    expect(
      sampleFrom({
        ...base,
        repository: "my-org/*",
        ref: "refs/heads/rel?",
        environment: "prod",
      }),
    ).toEqual({
      repository: "my-org/example",
      ref: "refs/heads/relx",
      environment: "prod",
    });
  });

  it("reads a result as used, shadowed or not matching", () => {
    const hit = {
      policy_id: "p1",
      matches: true,
      selected: true,
      failed_condition: "" as const,
      pattern: "",
      actual: "",
    };
    expect(testVerdict(hit, base)).toEqual({ kind: "used" });
    expect(
      testVerdict({ ...hit, selected: false }, { ...base, id: "p2" }),
    ).toEqual({ kind: "shadowed", by: "p2", otherTenant: false });
    expect(testVerdict({ ...hit, selected: false }, null, true)).toEqual({
      kind: "shadowed",
      by: "",
      otherTenant: true,
    });
    expect(
      testVerdict(
        {
          ...hit,
          matches: false,
          selected: false,
          failed_condition: "ref",
          pattern: "main",
          actual: "dev",
        },
        null,
      ),
    ).toEqual({
      kind: "no-match",
      condition: "ref",
      pattern: "main",
      actual: "dev",
    });
  });
});

describe("addresses", () => {
  it("makes the exchange address", () => {
    expect(exchangeUrl("https://kurra.example", "o 1")).toBe(
      "https://kurra.example/api/v1/organizations/o%201/workload-identity/exchange",
    );
  });
});
