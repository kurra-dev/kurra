import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { CredentialedEcosystem, CredentialScheme } from "../types";

export const credentialsKey = (tenantID: string) =>
  ["credentials", tenantID] as const;

export function useCredentials(tenantID: string) {
  return useQuery({
    queryKey: credentialsKey(tenantID),
    queryFn: () => api.tenants.credentials(tenantID),
  });
}

export function useCreateCredential(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      ecosystem: CredentialedEcosystem;
      upstream_id?: string;
      scheme: CredentialScheme;
      username?: string;
      secret: string;
    }) => api.tenants.createCredential(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: credentialsKey(tenantID) }),
  });
}

export function useDeleteCredential(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (credentialID: string) =>
      api.tenants.deleteCredential(tenantID, credentialID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: credentialsKey(tenantID) }),
  });
}
