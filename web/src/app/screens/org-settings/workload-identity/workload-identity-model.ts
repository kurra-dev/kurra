// Pure rules of the Workload identity section: the URL's overlay params, how a pattern reads, the checks the form runs
// before asking (the server repeats them) and how the server's refusals map onto fields.
import { APIError } from "../../../lib/api";
import {
  FAILED_CONDITIONS,
  type CreatePolicyInput,
  type FailedCondition,
  type PolicyRegistryScope,
  type TestPolicyResult,
  type TrustPolicy,
  type UpdatePolicyInput,
  type WorkloadProvider,
} from "../../../lib/types-workload-identity";

export const WI_READ = "workload_identity:read";
export const WI_WRITE = "workload_identity:write";
export const SP_WRITE = "service_principals:write";
export const WI_ANCHOR = "workload-identity";

/** The most characters a repository, ref or environment may have (the server's bound). */
export const PATTERN_MAX = 255;

// ---------------------------------------------------------------------------------------------------------------------
// URL state

/** The section's params, every one optional. They sit on the page's one path, so they carry the section's prefix. */
export type WorkloadIdentitySearch = {
  /** The policy open in the inspector (its id). */
  wiPolicy?: string;
  /** "add": the Add policy form is open. A word, not a flag: the router would parse `1` as a number. */
  wiNew?: string;
  /** The policy open in the Edit form (its id). */
  wiEdit?: string;
  /** The policy open in the Delete confirmation (its id). */
  wiDelete?: string;
  /** The ledger's search box. */
  wiQ?: string;
  /** The ledger's provider filter, a comma list. */
  wiProvider?: string;
  /** "current": only the policies of the tenant the person is working in. */
  wiTenant?: string;
};

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

/** Route `validateSearch` part: a stale or malformed value is dropped, never thrown on. */
export function validateWorkloadIdentitySearch(
  search: Record<string, unknown>,
): WorkloadIdentitySearch {
  return {
    ...(text(search.wiPolicy) ? { wiPolicy: text(search.wiPolicy)! } : {}),
    ...(search.wiNew === "add" ? { wiNew: "add" } : {}),
    ...(text(search.wiEdit) ? { wiEdit: text(search.wiEdit)! } : {}),
    ...(text(search.wiDelete) ? { wiDelete: text(search.wiDelete)! } : {}),
    ...(text(search.wiQ) ? { wiQ: text(search.wiQ)! } : {}),
    ...(text(search.wiProvider)
      ? { wiProvider: text(search.wiProvider)! }
      : {}),
    ...(search.wiTenant === "current" ? { wiTenant: "current" } : {}),
  };
}

export const providerFilter = (search: WorkloadIdentitySearch): string[] =>
  search.wiProvider
    ? [...new Set(search.wiProvider.split(",").filter(Boolean))]
    : [];

/** The filters in force: the search text, providers and tenant. */
export const appliedFilterCount = (search: WorkloadIdentitySearch) =>
  (search.wiQ?.trim() ? 1 : 0) +
  (providerFilter(search).length > 0 ? 1 : 0) +
  (search.wiTenant ? 1 : 0);

// ---------------------------------------------------------------------------------------------------------------------
// Patterns

export type PatternKind = "any" | "exact" | "wildcard";

/** How a repository or ref value matches: nothing entered is any, `*` or `?` is a wildcard, anything else is exact. */
export function patternKind(value: string): PatternKind {
  const v = value.trim();
  if (v === "") return "any";
  return /[*?]/.test(v) ? "wildcard" : "exact";
}

export type FieldProblem =
  | "repository-required"
  | "repository-only-wildcards"
  | "too-long"
  | "spaces"
  | "brackets"
  | "environment-wildcard"
  | "not-numeric";

/** The same checks the server runs on a repository, ref or environment value. Null when it passes. */
export function patternProblem(
  field: "repository" | "ref" | "environment",
  value: string,
): FieldProblem | null {
  if (field === "repository") {
    if (value.trim() === "") return "repository-required";
    if (value.replace(/[*?/]/g, "") === "") return "repository-only-wildcards";
  }
  if (value.length > PATTERN_MAX) return "too-long";
  if (/\s/.test(value)) return "spaces";
  if (/[[\]\\]/.test(value)) return "brackets";
  if (field === "environment" && /[*?]/.test(value))
    return "environment-wildcard";
  return null;
}

export const isNumericId = (value: string) =>
  value === "" || /^[0-9]{1,20}$/.test(value);

// ---------------------------------------------------------------------------------------------------------------------
// The form

/** What the form holds, as strings and sets, before it becomes a request. */
export interface PolicyDraft {
  provider: string;
  repository: string;
  ref: string;
  environment: string;
  servicePrincipalId: string;
  permissions: readonly string[];
  registryScope: PolicyRegistryScope;
  registryIds: readonly string[];
  repositoryId: string;
  repositoryOwnerId: string;
}

export function draftOf(policy: TrustPolicy): PolicyDraft {
  return {
    provider: policy.provider,
    repository: policy.repository,
    ref: policy.ref,
    environment: policy.environment,
    servicePrincipalId: policy.service_principal_id,
    permissions: [...policy.permissions].sort(),
    registryScope: policy.registry_scope,
    registryIds: [...policy.registry_ids].sort(),
    repositoryId: policy.repository_id,
    repositoryOwnerId: policy.repository_owner_id,
  };
}

/** The create request, with the tenant fixed to the one the person is working in. */
export function createInput(
  draft: PolicyDraft,
  tenantId: string,
): CreatePolicyInput {
  return {
    provider: draft.provider,
    repository: draft.repository.trim(),
    ref: draft.ref.trim(),
    environment: draft.environment.trim(),
    tenant_id: tenantId,
    service_principal_id: draft.servicePrincipalId,
    permissions: [...draft.permissions].sort(),
    registry_scope: draft.registryScope,
    registry_ids:
      draft.registryScope === "selected" ? [...draft.registryIds].sort() : [],
    ...(draft.repositoryId.trim()
      ? { repository_id: draft.repositoryId.trim() }
      : {}),
    ...(draft.repositoryOwnerId.trim()
      ? { repository_owner_id: draft.repositoryOwnerId.trim() }
      : {}),
  };
}

const sameList = (a: readonly string[], b: readonly string[]) =>
  a.length === b.length &&
  [...a].sort().every((v, i) => v === [...b].sort()[i]);

/**
 * The edit request: only what differs from the saved policy. Empty when nothing does. The numeric ids are sent only when
 * changed (an empty value unbinds), and a changed repository without them tells the server to drop the old binding.
 */
export function updateInput(
  policy: TrustPolicy,
  draft: PolicyDraft,
): UpdatePolicyInput {
  const out: UpdatePolicyInput = {};
  if (draft.repository.trim() !== policy.repository)
    out.repository = draft.repository.trim();
  if (draft.ref.trim() !== policy.ref) out.ref = draft.ref.trim();
  if (draft.environment.trim() !== policy.environment)
    out.environment = draft.environment.trim();
  if (draft.servicePrincipalId !== policy.service_principal_id)
    out.service_principal_id = draft.servicePrincipalId;
  if (!sameList(draft.permissions, policy.permissions))
    out.permissions = [...draft.permissions].sort();
  if (draft.registryScope !== policy.registry_scope)
    out.registry_scope = draft.registryScope;
  if (
    draft.registryScope === "selected" &&
    !sameList(draft.registryIds, policy.registry_ids)
  )
    out.registry_ids = [...draft.registryIds].sort();
  if (draft.repositoryId.trim() !== policy.repository_id)
    out.repository_id = draft.repositoryId.trim();
  if (draft.repositoryOwnerId.trim() !== policy.repository_owner_id)
    out.repository_owner_id = draft.repositoryOwnerId.trim();
  return out;
}

/** The field-level problems of a draft, by field name; empty when it can be sent. */
export function draftProblems(
  draft: PolicyDraft,
  needs: { environment: boolean; ids: boolean },
): Record<
  string,
  | FieldProblem
  | "principal-required"
  | "permissions-required"
  | "registries-required"
> {
  const out: Record<
    string,
    | FieldProblem
    | "principal-required"
    | "permissions-required"
    | "registries-required"
  > = {};
  const repository = patternProblem("repository", draft.repository);
  if (repository) out.repository = repository;
  const ref = patternProblem("ref", draft.ref);
  if (ref) out.ref = ref;
  if (needs.environment) {
    const environment = patternProblem("environment", draft.environment);
    if (environment) out.environment = environment;
  }
  if (needs.ids) {
    if (!isNumericId(draft.repositoryId.trim()))
      out.repository_id = "not-numeric";
    if (!isNumericId(draft.repositoryOwnerId.trim()))
      out.repository_owner_id = "not-numeric";
  }
  if (!draft.servicePrincipalId)
    out.service_principal_id = "principal-required";
  if (draft.permissions.length === 0) out.permissions = "permissions-required";
  if (draft.registryScope === "selected" && draft.registryIds.length === 0)
    out.registry_ids = "registries-required";
  return out;
}

// ---------------------------------------------------------------------------------------------------------------------
// What the server refuses

export type PolicyRefusal =
  | { kind: "licensed" }
  | { kind: "wrong-tenant" }
  | { kind: "escalation"; keys: string[]; registries: boolean }
  | { kind: "outside-role"; keys: string[] }
  | { kind: "not-registry"; keys: string[] }
  | { kind: "conflict" }
  | { kind: "gone" }
  | { kind: "fields"; fields: Record<string, string> }
  | { kind: "forbidden" };

const keyOf = (message: string) => message.split(" ")[0] ?? "";

/** A create, update or delete refusal, by what the person can fix. Null for anything else (shown as a generic failure). */
export function policyRefusal(error: unknown): PolicyRefusal | null {
  if (!(error instanceof APIError)) return null;
  const details = error.details ?? [];
  if (error.status === 403 && /not licensed/i.test(error.message))
    return { kind: "licensed" };
  if (error.status === 403 && error.code === "permission_escalation") {
    const keys = details
      .filter((d) => d.field === "permissions")
      .map((d) => d.message);
    const registries = details.some(
      (d) => d.field === "registry_scope" || d.field === "registry_ids",
    );
    return { kind: "escalation", keys, registries };
  }
  if (error.status === 403 && details.some((d) => d.field === "tenant_id"))
    return { kind: "wrong-tenant" };
  if (error.status === 403) return { kind: "forbidden" };
  if (error.status === 404) return { kind: "gone" };
  if (error.status === 409) return { kind: "conflict" };
  if (error.status === 422) {
    if (
      details.some((d) =>
        /not granted by the service principal/.test(d.message),
      )
    )
      return {
        kind: "outside-role",
        keys: details
          .filter((d) => d.field === "permissions")
          .map((d) => keyOf(d.message)),
      };
    if (details.some((d) => /not a registry permission/.test(d.message)))
      return {
        kind: "not-registry",
        keys: details
          .filter((d) => d.field === "permissions")
          .map((d) => keyOf(d.message)),
      };
    const fields: Record<string, string> = {};
    for (const d of details) fields[d.field] ??= d.message;
    if (Object.keys(fields).length > 0) return { kind: "fields", fields };
  }
  return null;
}

// ---------------------------------------------------------------------------------------------------------------------
// The dry run

/** A sample for the test panel from a policy: its own values, with each wildcard filled in by a plausible word. */
export function sampleFrom(policy: TrustPolicy) {
  const fill = (v: string) => v.replace(/\*/g, "example").replace(/\?/g, "x");
  return {
    repository: fill(policy.repository),
    ref: fill(policy.ref),
    environment: policy.environment,
  };
}

/** The result of a dry run for one policy, as the panel states it. */
export type TestVerdict =
  | { kind: "used" }
  | { kind: "shadowed"; by: string }
  | {
      kind: "no-match";
      condition: FailedCondition;
      pattern: string;
      actual: string;
    };

/** The spec types the failed condition as a string, empty when the policy matches; an empty or unknown one reads as the repository. */
const failedCondition = (value: string): FailedCondition =>
  (FAILED_CONDITIONS as readonly string[]).includes(value)
    ? (value as FailedCondition)
    : "repository";

export function testVerdict(
  result: TestPolicyResult,
  winner: TrustPolicy | null,
): TestVerdict {
  if (result.selected) return { kind: "used" };
  if (result.matches) return { kind: "shadowed", by: winner?.id ?? "" };
  return {
    kind: "no-match",
    condition: failedCondition(result.failed_condition),
    pattern: result.pattern,
    actual: result.actual,
  };
}

// ---------------------------------------------------------------------------------------------------------------------
// Display

/** A policy's registry scope, for the ledger: how many registries, or every one. */
export const registryCount = (policy: TrustPolicy) =>
  policy.registry_scope === "all" ? null : policy.registry_ids.length;

/** The provider's display name; the raw id when this server no longer lists it. */
export function providerName(
  providers: readonly WorkloadProvider[] | undefined,
  id: string,
): string {
  return providers?.find((p) => p.id === id)?.display_name ?? id;
}

/** Whether a policy can be changed from the tenant the person works in. */
export const editableHere = (policy: TrustPolicy, tenantId: string) =>
  policy.tenant_id === tenantId;

/** A deleted-principal policy never matches: it can only be removed. */
export const isDead = (policy: TrustPolicy) => policy.service_principal_deleted;

export const shortId = (id: string) => id.slice(0, 8);

/** The address a CI job posts its identity token to. */
export const exchangeUrl = (origin: string, orgId: string) =>
  `${origin}/api/v1/organizations/${encodeURIComponent(orgId)}/workload-identity/exchange`;
