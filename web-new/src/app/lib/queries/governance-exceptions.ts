// Exceptions (decision "allow") on the governance override API, used by the Blocked packages drawer.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import { queryString } from "../query-string";
import type { GovernanceException } from "../types-shell";
import { blockedKeys } from "./blocked-artifacts";
import { detailApi } from "./package-detail";
import { overridesKey } from "./governance";

const base = (tenantID: string) =>
  `/api/v1/tenants/${tenantID}/artifacts/governance`;

export interface ExceptionRequest {
  ecosystem: string;
  name: string;
  version?: string;
  decision: "allow";
  reason: string;
  scope:
    | "all"
    | "advisory"
    | "license"
    | "min_age"
    | "reputation"
    | "signature"
    | "attestation";
  accepted_advisory_ids?: string[];
  expires_at?: string;
}

/** A manual block: every pull of the version (every version when `version` is omitted) is refused. */
export interface BlockRequest {
  ecosystem: string;
  name: string;
  version?: string;
  decision: "block";
  reason: string;
}

/** Every exception for one package (all its versions). */
export const packageExceptionsOptions = (
  tenantID: string,
  ecosystem: string,
  name: string,
) =>
  queryOptions({
    queryKey: [...overridesKey(tenantID), "exceptions", ecosystem, name],
    queryFn: ({ signal }) =>
      request<{ data: GovernanceException[] }>(
        "GET",
        `${base(tenantID)}${queryString({
          q: name,
          decision: "allow",
          ecosystem,
          limit: 200,
        })}`,
        undefined,
        { signal },
      ).then((r) => r.data),
  });

/** Every exception for one package (all its versions); `enabled` is false until an excepted entry is open. */
export function usePackageExceptions(
  tenantID: string,
  ecosystem: string,
  name: string,
  enabled: boolean,
) {
  return useQuery({
    ...packageExceptionsOptions(tenantID, ecosystem, name),
    enabled,
  });
}

/** Add and remove an exception, and block a package; all refresh the blocked list, the open entry and the governance queries. */
export function useExceptionWrites(tenantID: string) {
  const queryClient = useQueryClient();
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({
        queryKey: blockedKeys.prefix(tenantID),
      }),
      queryClient.invalidateQueries({ queryKey: overridesKey(tenantID) }),
      queryClient.invalidateQueries({ queryKey: ["artifact", tenantID] }),
    ]);
  const add = useMutation({
    mutationFn: (body: ExceptionRequest) =>
      request<GovernanceException>("POST", base(tenantID), body),
    onSuccess: refresh,
  });
  const remove = useMutation({
    mutationFn: (ref: {
      ecosystem: string;
      name: string;
      version?: string;
      reason?: string;
    }) => detailApi.clearGovernance(tenantID, ref),
    onSuccess: refresh,
  });
  const block = useMutation({
    mutationFn: (body: BlockRequest) =>
      request<GovernanceException>("POST", base(tenantID), body),
    onSuccess: refresh,
  });
  return { add, remove, block };
}
