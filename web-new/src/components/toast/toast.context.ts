import { createContext, useContext, useMemo } from "react";

import {
  defaultToastStore,
  toastApiFor,
  type ToastApi,
  type ToastStore,
} from "./toast.store";

export const StoreContext = createContext<ToastStore | null>(null);

/** The imperative API bound to the provider's store; the shared `toast` when none is mounted. */
export function useToast(): ToastApi {
  const store = useContext(StoreContext) ?? defaultToastStore;
  return useMemo(() => toastApiFor(store), [store]);
}
