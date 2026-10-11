// The calls of the select-organization page (a signed-out browser holding a one-time token). The token goes only to
// these endpoints, and never into a query key: keys are visible to devtools and error reports.
import { queryOptions, useMutation, useQuery } from "@tanstack/react-query";

import { request } from "../api";

/** One organization the GitHub identity belongs to. `role` may be empty. */
export interface OrganizationChoice {
  id: string;
  name: string;
  role: string;
  tenant_count: number;
}

/** GET /oauth/github/select-organization?token=T */
export interface SelectOrganizationInfo {
  login: string;
  name: string;
  avatar_url: string;
  organizations: OrganizationChoice[];
}

const BASE = "/oauth/github/select-organization";

export const selectOrganizationApi = {
  info: (token: string, signal?: AbortSignal) =>
    request<SelectOrganizationInfo>(
      "GET",
      `${BASE}?token=${encodeURIComponent(token)}`,
      undefined,
      { signal },
    ),
  choose: (input: { token: string; organization_id: string }) =>
    request<{ ok: true }>("POST", BASE, input),
  newOrganization: (token: string) =>
    request<{ onboarding_token: string }>("POST", `${BASE}/new-organization`, {
      token,
    }),
};

export const selectOrganizationInfoOptions = (token: string) =>
  queryOptions({
    queryKey: ["select-organization"],
    queryFn: ({ signal }) => selectOrganizationApi.info(token, signal),
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  });

/** Reading the list does not use up the token, so it is repeatable. */
export function useSelectOrganizationInfo(token: string) {
  return useQuery({
    ...selectOrganizationInfoOptions(token),
    enabled: token !== "",
  });
}

export function useChooseOrganization() {
  return useMutation({ mutationFn: selectOrganizationApi.choose });
}

export function useNewOrganization() {
  return useMutation({ mutationFn: selectOrganizationApi.newOrganization });
}
