import { useMutation, useQuery } from "@tanstack/react-query";

import { api } from "../api";

// Neither query retries — a 404 here almost always means this
// deployment simply isn't built with -tags saas (no Stripe integration
// at all), not a transient failure worth three retries before the
// screen can render its "not available" state. See billing.tsx.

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
