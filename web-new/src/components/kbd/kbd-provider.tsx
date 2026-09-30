import { useMemo, useRef, useState, type ReactNode } from "react";

import { warnOnce } from "@/hooks";

import {
  KbdContext,
  MAX_VISIBLE_HINTS,
  type KbdContextValue,
} from "./kbd-context";
import type { KbdPlatform, KbdRegistrySource } from "./kbd-types";

/** Platform is a constant for the session (KBD-04): `userAgentData` first, then `navigator.platform`. */
function detectPlatform(): KbdPlatform {
  const nav =
    typeof navigator === "undefined"
      ? undefined
      : (navigator as Navigator & { userAgentData?: { platform?: string } });
  const hint = nav?.userAgentData?.platform || nav?.platform || "";
  return /mac|iphone|ipad|ipod/i.test(hint) ? "apple" : "other";
}

export type KbdProviderProps = {
  children: ReactNode;
  registry: KbdRegistrySource;
  /** Test override. Read once at mount; later changes are ignored (KBD-04). */
  platform?: KbdPlatform;
};

/** App-root provider: carries the platform and the registry source. Without it `Kbd` renders nothing. */
export function KbdProvider({
  children,
  registry,
  platform,
}: KbdProviderProps) {
  const [chosen] = useState<KbdPlatform>(() => platform ?? detectPlatform());
  const hints = useRef(0);
  const value = useMemo<KbdContextValue>(
    () => ({
      registry,
      platform: chosen,
      registerHint: () => {
        hints.current += 1;
        if (hints.current > MAX_VISIBLE_HINTS) {
          warnOnce(
            "kbd:max-hints",
            `More than ${MAX_VISIBLE_HINTS} Kbd hints in one view (KBD-12).`,
          );
        }
        return () => {
          hints.current -= 1;
        };
      },
    }),
    [registry, chosen],
  );
  return <KbdContext.Provider value={value}>{children}</KbdContext.Provider>;
}
