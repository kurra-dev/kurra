import { useMutation, useQuery } from "@tanstack/react-query";

import { api } from "../api";

// Neither query retries: both succeed with a 200 either way (real data,
// or NotAvailable on a deployment not built with -tags saas), so there's
// never a transient failure worth retrying before the screen can render.
// See billing.tsx.

export const billingPlansKey = (orgID: string) =>
  ["billing", "plans", orgID] as const;

export function useBillingPlans(orgID: string) {
  return useQuery({
    queryKey: billingPlansKey(orgID),
    queryFn: () => api.organizations.billingPlans(orgID),
    retry: false,
  });
}

export const billingSubscriptionKey = (orgID: string) =>
  ["billing", "subscription", orgID] as const;

export function useBillingSubscription(orgID: string) {
  return useQuery({
    queryKey: billingSubscriptionKey(orgID),
    queryFn: () => api.organizations.billingSubscription(orgID),
    retry: false,
  });
}

export function useCreateCheckout(orgID: string) {
  return useMutation({
    mutationFn: (priceID: string) =>
      api.organizations.billingCheckout(orgID, priceID),
  });
}
