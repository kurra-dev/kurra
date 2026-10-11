// Shapes for Organization > Settings > Workload identity (enterprise/workloadidentity/routes.go, providers.go,
// policy.go), from the generated schema.
import { allOf, type Schema } from "./api-types";
import type { Body } from "./request-body";

/** A rule: which CI workloads (by provider, repository, ref and environment) may trade their token for a kurra token. */
export type TrustPolicy = Schema<"WorkloadIdentityTrustPolicy">;

export type PolicyRegistryScope = TrustPolicy["registry_scope"];

// The spec has no schema for the list envelope, only for its meta.
export interface PolicyPage {
  data: TrustPolicy[];
  meta: Schema<"WorkloadIdentityTrustPolicyListMeta">;
}

export interface PolicyFilter {
  q?: string | undefined;
  providers?: readonly string[] | undefined;
  tenantId?: string | undefined;
}

/** What one policy field means for one provider. */
export type ProviderField = Schema<"WorkloadIdentityProviderField">;

/** A CI provider this server has registered. */
export type WorkloadProvider = Schema<"WorkloadIdentityProvider">;

/** POST .../trust-policies. */
export type CreatePolicyInput = Body<
  Schema<"CreateWorkloadIdentityTrustPolicyRequest">,
  | "provider"
  | "repository"
  | "ref"
  | "environment"
  | "tenant_id"
  | "service_principal_id"
  | "permissions"
  | "registry_scope"
  | "registry_ids"
>;

/** PATCH .../trust-policies/{id}: only the fields sent change. */
export type UpdatePolicyInput = Body<
  Schema<"UpdateWorkloadIdentityTrustPolicyRequest">
>;

/** POST .../trust-policies/test. */
export type TestPolicyInput = Body<
  Schema<"TestWorkloadIdentityTrustPolicyRequest">,
  "provider" | "repository" | "ref" | "environment"
>;

/**
 * The conditions a sample can fail, as the console words them. The spec types `failed_condition` as a plain string
 * (empty when the policy matches).
 */
export type FailedCondition =
  | "provider"
  | "service_principal_deleted"
  | "repository"
  | "ref"
  | "environment"
  | "repository_id"
  | "repository_owner_id";
export const FAILED_CONDITIONS = allOf<FailedCondition>()([
  "provider",
  "service_principal_deleted",
  "repository",
  "ref",
  "environment",
  "repository_id",
  "repository_owner_id",
]);

export type TestPolicyResult = Schema<"TestWorkloadIdentityTrustPolicyResult">;

export type TestPolicyResponse =
  Schema<"TestWorkloadIdentityTrustPolicyResponse">;
