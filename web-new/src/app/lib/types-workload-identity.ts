// Response shapes for Organization > Settings > Workload identity (enterprise/workloadidentity/routes.go, providers.go, policy.go).

export type PolicyRegistryScope = "all" | "selected";

/** A rule: which CI workloads (by provider, repository, ref and environment) may trade their token for a kurra token. */
export interface TrustPolicy {
  id: string;
  organization_id: string;
  /** A provider id from the providers endpoint, such as `github_actions`. */
  provider: string;
  /** Exact, or a pattern where `*` and `?` are wildcards that never cross a `/`. Never empty. */
  repository: string;
  /** Exact or a pattern; empty means any ref. */
  ref: string;
  /** Exact only; empty means any environment. */
  environment: string;
  tenant_id: string;
  tenant_name: string;
  service_principal_id: string;
  service_principal_name: string;
  /** The principal was deleted: the policy never matches and can only be removed. */
  service_principal_deleted: boolean;
  permissions: string[];
  registry_scope: PolicyRegistryScope;
  registry_ids: string[];
  created_by: string;
  created_by_email: string;
  created_at: string;
  /** GitHub Actions only: numeric ids the policy is bound to; empty when unbound. */
  repository_id: string;
  repository_owner_id: string;
}

export interface PolicyPage {
  data: TrustPolicy[];
  meta: { has_more: boolean; next_cursor?: string; total: number };
}

export interface PolicyFilter {
  q?: string | undefined;
  providers?: readonly string[] | undefined;
  tenantId?: string | undefined;
}

/** What one policy field means for one provider. */
export interface ProviderField {
  /** The platform's own word for it, such as "Project path". */
  label: string;
  /** The token claim the value is read from. */
  claim: string;
  example: string;
}

/** A CI provider this server has registered. */
export interface WorkloadProvider {
  id: string;
  display_name: string;
  /** The token issuer, or a pattern when each customer has its own. */
  issuer: string;
  issuer_is_pattern: boolean;
  /** The exact audience every token must be requested with. */
  audience: string;
  repository: ProviderField;
  ref: ProviderField;
  /** Null where the platform has no environment claim. */
  environment: ProviderField | null;
  /** A policy may be bound to the platform's numeric repository and owner ids. */
  immutable_ids: boolean;
  example_subject: string;
}

/** POST .../trust-policies. */
export interface CreatePolicyInput {
  provider: string;
  repository: string;
  ref: string;
  environment: string;
  tenant_id: string;
  service_principal_id: string;
  permissions: readonly string[];
  registry_scope: PolicyRegistryScope;
  registry_ids: readonly string[];
  repository_id?: string;
  repository_owner_id?: string;
}

/** PATCH .../trust-policies/{id}: only the fields sent change. */
export type UpdatePolicyInput = Partial<
  Omit<CreatePolicyInput, "provider" | "tenant_id">
>;

/** POST .../trust-policies/test. */
export interface TestPolicyInput {
  provider: string;
  repository: string;
  ref: string;
  environment: string;
  repository_id?: string;
  repository_owner_id?: string;
  /** Narrows the results to this policy; the winner is still the one an exchange would use. */
  policy_id?: string;
}

export type FailedCondition =
  | "provider"
  | "service_principal_deleted"
  | "repository"
  | "ref"
  | "environment"
  | "repository_id"
  | "repository_owner_id";

export interface TestPolicyResult {
  policy_id: string;
  matches: boolean;
  /** The policy an exchange would use. */
  selected: boolean;
  /** The first condition the sample does not meet; empty when the policy matches. */
  failed_condition: FailedCondition | "";
  /** The policy's value for that condition. */
  pattern: string;
  /** The sample's value for it. */
  actual: string;
}

export interface TestPolicyResponse {
  matched: boolean;
  winner: TrustPolicy | null;
  results: TestPolicyResult[];
}
