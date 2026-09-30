import {
  useCallback,
  useEffect,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type CSSProperties,
  type ReactNode,
} from "react";
import { Slot } from "@radix-ui/react-slot";

import { useMergedRef, useReducedMotion } from "@/hooks";
import { cn } from "@/lib/utils";

import { StickyContext } from "./sticky-context";
import { useStickyRegion } from "./sticky-hooks";
import { stickyKindSpec, type StickyKind } from "./sticky-plan";
import { StickyStore } from "./sticky-store";
import { stickyRegionVariants } from "./sticky-regions.variants";

export type StickyScopeProps = ComponentProps<"div"> & { asChild?: boolean };

/** The scroll container: owns the budget and the scroll padding (STK-06, STK-10). Never writes `data-short`. */
export function StickyScope({
  asChild = false,
  className,
  style,
  ref,
  children,
  ...rest
}: StickyScopeProps): ReactNode {
  const [store] = useState(() => new StickyStore());
  const snap = useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    store.getSnapshot,
  );
  const reduced = useReducedMotion();
  const setScope = useCallback(
    (node: HTMLElement | null) => store.setScope(node),
    [store],
  );
  const merged = useMergedRef<HTMLDivElement>(setScope, ref);

  useEffect(() => store.attach(), [store]);

  const { keyboardOpen } = snap.plan;
  useEffect(() => {
    const active = document.activeElement;
    if (!keyboardOpen || !(active instanceof HTMLElement)) return;
    if (!store.scopeEl?.contains(active)) return;
    active.scrollIntoView({
      block: "center",
      behavior: reduced ? "auto" : "smooth",
    });
  }, [keyboardOpen, reduced, store]);

  const Comp = asChild ? Slot : "div";
  const scopeStyle = {
    ...style,
    "--x-sticky-stack-h": `${snap.stackH}px`,
    "--x-sticky-bottom-h": `${snap.bottomH}px`,
    scrollPaddingTop: "var(--x-sticky-stack-h)",
    scrollPaddingBottom: "var(--x-sticky-bottom-h)",
  } as CSSProperties;

  return (
    <StickyContext value={store}>
      <Comp
        ref={merged}
        data-slot="sticky-scope"
        className={className}
        style={scopeStyle}
        {...rest}
      >
        {children}
      </Comp>
    </StickyContext>
  );
}

export type StickyRegionProps = ComponentProps<"div"> & {
  kind: StickyKind;
  surface?: "surface" | "subtle";
  enabled?: boolean;
  asChild?: boolean;
};

export function StickyRegion({
  kind,
  surface = "surface",
  enabled = true,
  asChild = false,
  className,
  style,
  ref,
  ...rest
}: StickyRegionProps): ReactNode {
  const region = useStickyRegion(kind, { surface, enabled });
  const merged = useMergedRef<HTMLDivElement>(region.ref, ref);
  const Comp = asChild ? Slot : "div";
  return (
    <Comp
      ref={merged}
      {...region.props}
      className={cn(
        stickyRegionVariants({ surface, edge: stickyKindSpec(kind).edge }),
        className,
      )}
      style={{ ...style, ...region.style }}
      {...rest}
    />
  );
}
