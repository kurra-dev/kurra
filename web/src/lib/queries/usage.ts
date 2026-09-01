import { useQuery } from "@tanstack/react-query";

import { api } from "../api";

export function useTenantUsage(tenantID: string) {
  return useQuery({
    queryKey: ["usage", tenantID],
    queryFn: () => api.tenants.usage(tenantID),
  });
}
