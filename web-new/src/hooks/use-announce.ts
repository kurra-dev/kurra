import { createContext, useContext } from "react";

export type Politeness = "polite" | "assertive";
export type AnnounceOptions = {
  readonly politeness?: Politeness;
  /** Coalescing key (LVR-05), convention `<slug>:<topic>`: a newer message with the same key replaces a pending one. */
  readonly key?: string;
};
export type Announce = (message: string, options?: AnnounceOptions) => void;

/**
 * The `live-region` component provides this (one polite and one assertive region per
 * app, CC-41). It is defined here, in layer 0, so components import `useAnnounce`
 * from `@/hooks` and never from `live-region` (R-27). Never pass a secret (LVR-08).
 */
export const AnnounceContext = createContext<Announce | null>(null);

const noopAnnounce: Announce = () => {};

/**
 * Announce a message through the shared live region. Stable identity from the provider.
 * Outside the provider: throws in development (naming the provider), no-op in production.
 */
export function useAnnounce(): Announce {
  const announce = useContext(AnnounceContext);
  if (announce) return announce;
  if (import.meta.env.DEV) {
    throw new Error(
      "useAnnounce must be used within LiveRegionProvider (mount a LiveRegion at the app root, CC-63).",
    );
  }
  return noopAnnounce;
}
