import { useEffect, useRef, type ComponentProps, type ReactNode } from "react";

import { EcosystemGlyph, Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useDelayedFlag, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useEcosystemTileMessages,
  type EcosystemTileMessages,
} from "./ecosystem-tile.messages";
import { ECOSYSTEM_NAMES, type Ecosystem } from "./ecosystem-tile.registry";
import {
  GLYPH_PX,
  ecosystemTileVariants,
  markVariants,
} from "./ecosystem-tile.variants";

export type EcosystemTileSize = "sm" | "md" | "lg";

type Forbidden = "children" | "role" | "onClick" | "tabIndex";

export type EcosystemTileProps = Omit<ComponentProps<"span">, Forbidden> & {
  variant?: "glyph" | "named";
  size?: EcosystemTileSize;
  selected?: boolean;
  disabled?: boolean;
  loading?: boolean;
  messages?: Partial<EcosystemTileMessages>;
} & (
    | { ecosystem: Ecosystem; name?: never }
    | { ecosystem: "unknown"; name: string }
  );

/** The loading square (also used by the states file). */
export function EcosystemTileSkeleton({
  size = "md",
  className,
}: {
  size?: EcosystemTileSize;
  className?: string;
}) {
  return (
    <Skeleton
      variant="tile"
      className={cn(
        size === "sm" && "size-5",
        size === "lg" && "size-8",
        className,
      )}
    />
  );
}

/**
 * Identifies an ecosystem by its monochrome glyph, with or without its name. Never letters (ECO-01):
 * an unknown ecosystem gets the generic package glyph plus the supplied name (ECO-07).
 */
export function EcosystemTile({
  ecosystem,
  name,
  variant = "named",
  size = "md",
  selected = false,
  disabled = false,
  loading = false,
  messages,
  className,
  ref,
  ...rest
}: EcosystemTileProps) {
  const msg = { ...useEcosystemTileMessages(), ...messages };
  const own = useRef<HTMLSpanElement>(null);
  const mergedRef = useMergedRef(own, ref);
  const shown = useDelayedFlag(loading);

  useEffect(() => {
    if (
      size === "lg" &&
      !own.current?.closest('[data-slot="card"],[data-slot="card-group"]')
    ) {
      warnOnce(
        "ecosystem-tile:lg",
        'EcosystemTile size="lg" belongs in a choice card (ECO-03).',
      );
    }
  }, [size]);

  const label =
    ecosystem === "unknown" ? (name ?? "") : ECOSYSTEM_NAMES[ecosystem];
  const px = GLYPH_PX[size];
  const common = {
    "data-slot": "ecosystem-tile",
    "data-variant": variant,
    "data-size": size,
    "data-disabled": disabled ? "" : undefined,
    "data-selected": selected ? "" : undefined,
  } as const;

  if (loading) {
    return (
      <span
        {...rest}
        {...common}
        ref={mergedRef}
        data-loading=""
        aria-busy="true"
        className={cn(
          ecosystemTileVariants({ variant: "glyph", size }),
          size === "sm" && "w-5",
          size === "md" && "w-6",
          size === "lg" && "w-8",
          className,
        )}
      >
        {shown && <EcosystemTileSkeleton size={size} />}
        <span className="sr-only">{msg.loadingLabel}</span>
      </span>
    );
  }

  const mark: ReactNode = (
    <span
      data-slot="ecosystem-tile-mark"
      aria-hidden={variant === "named" ? true : undefined}
      className={markVariants({
        size,
        tone: disabled ? "disabled" : "default",
      })}
    >
      {ecosystem === "unknown" ? (
        <Icon name="package" size={px} />
      ) : (
        <EcosystemGlyph ecosystem={ecosystem} size={px} />
      )}
    </span>
  );

  if (variant === "glyph") {
    const root = (
      <span
        {...rest}
        {...common}
        ref={mergedRef}
        role="img"
        aria-label={label}
        className={cn(ecosystemTileVariants({ variant, size }), className)}
      >
        {mark}
      </span>
    );
    return (
      <Tooltip kind="name">
        <TooltipTrigger asChild>{root}</TooltipTrigger>
        <TooltipContent>{label}</TooltipContent>
      </Tooltip>
    );
  }

  return (
    <span
      {...rest}
      {...common}
      ref={mergedRef}
      className={cn(ecosystemTileVariants({ variant, size }), className)}
    >
      {mark}
      <span data-slot="ecosystem-name" className="min-w-0">
        {label}
      </span>
    </span>
  );
}
