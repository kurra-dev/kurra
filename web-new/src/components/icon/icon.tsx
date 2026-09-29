import type { ComponentProps, CSSProperties } from "react";

import { cn } from "@/lib/utils";

import { CACHE_STATE_SHAPES, type CacheState } from "./cache-state";
import { ECOSYSTEMS, isEcosystemId, type EcosystemId } from "./ecosystems";
import {
  REGISTRY,
  VERDICT_REGISTRY,
  type IconName,
  type IconVerdict,
} from "./registry";

/** The G-35 size set. 48 is the empty-state glyph only (ICN-01). */
export const ICON_SIZES = [12, 16, 18, 20, 48] as const;
export type IconSize = (typeof ICON_SIZES)[number];

type AccessibleName =
  | { "aria-label": string; "aria-labelledby"?: never }
  | { "aria-labelledby": string; "aria-label"?: never };
type IconNaming =
  AccessibleName | { "aria-label"?: undefined; "aria-labelledby"?: undefined };

type IconSvgProps = Omit<
  ComponentProps<"svg">,
  | "children"
  | "width"
  | "height"
  | "viewBox"
  | "fill"
  | "stroke"
  | "strokeWidth"
  | "color"
  | "opacity"
  | "role"
  | "aria-hidden"
  | "focusable"
  | "aria-label"
  | "aria-labelledby"
  | "name"
>;

export type IconProps = IconSvgProps &
  IconNaming & {
    /** Concept name from the owned registry: one glyph per meaning (ICN-11). */
    name: IconName;
    /** The G-35 set, never px elsewhere (CC-29). 48 only in an empty state (ICN-01). Default 16. */
    size?: IconSize;
    /** `first-line` centers the glyph on the first line box of multi-line text (ICN-09). */
    align?: "center" | "first-line";
  };

/** Rendered stroke is 1.5px at every size (ICN-02): the attribute is scaled against the 24-unit box. */
const strokeFor = (size: number) => (1.5 * 24) / size;

function naming(props: {
  "aria-label"?: string | undefined;
  "aria-labelledby"?: string | undefined;
}): {
  role?: "img";
  "aria-hidden"?: true;
  "aria-label"?: string;
  "aria-labelledby"?: string;
  focusable: "false";
} {
  const named =
    props["aria-label"] !== undefined || props["aria-labelledby"] !== undefined;
  if (!named) return { "aria-hidden": true, focusable: "false" };
  return {
    role: "img",
    focusable: "false",
    ...(props["aria-label"] !== undefined
      ? { "aria-label": props["aria-label"] }
      : {}),
    ...(props["aria-labelledby"] !== undefined
      ? { "aria-labelledby": props["aria-labelledby"] }
      : {}),
  };
}

const svgBase = "shrink-0 align-middle";

/** UI, section and state icons: presentational `<svg>`, decorative unless named. */
export function Icon({
  name,
  size = 16,
  align = "center",
  className,
  style,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledby,
  ...rest
}: IconProps) {
  const Glyph = REGISTRY[name].component;
  const alignStyle: CSSProperties | undefined =
    align === "first-line"
      ? { marginBlockStart: `calc((1lh - ${size}px) / 2)` }
      : undefined;
  return (
    <Glyph
      {...rest}
      {...naming({
        "aria-label": ariaLabel,
        "aria-labelledby": ariaLabelledby,
      })}
      data-slot="icon"
      data-size={size}
      size={size}
      strokeWidth={1.5}
      absoluteStrokeWidth
      className={cn(svgBase, align === "first-line" && "self-start", className)}
      style={{ ...alignStyle, ...style }}
    />
  );
}

export type VerdictIconProps = IconSvgProps & {
  verdict: IconVerdict;
  size?: Exclude<IconSize, 48>;
};

/** Verdict glyph (ICN-07). Always decorative: the verdict word sits beside it (ICN-06). */
export function VerdictIcon({
  verdict,
  size = 16,
  className,
  style,
  ...rest
}: VerdictIconProps) {
  const Glyph = VERDICT_REGISTRY[verdict].component;
  return (
    <Glyph
      {...rest}
      aria-hidden
      focusable="false"
      data-slot="icon"
      data-size={size}
      size={size}
      strokeWidth={1.5}
      absoluteStrokeWidth
      className={cn(svgBase, className)}
      style={style}
    />
  );
}

export type CacheStateIconProps = IconSvgProps & {
  state: CacheState;
  size?: Exclude<IconSize, 48>;
};

/** Cache-state glyph: shape only, no hue (ICN-10). Always decorative; Hit, Miss, Stale text sits beside it. */
export function CacheStateIcon({
  state,
  size = 16,
  className,
  style,
  ...rest
}: CacheStateIconProps) {
  return (
    <svg
      {...rest}
      aria-hidden="true"
      focusable="false"
      data-slot="icon"
      data-size={size}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={strokeFor(size)}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={cn(svgBase, className)}
      style={style}
    >
      {CACHE_STATE_SHAPES[state].shapes.map((s, i) =>
        s.kind === "circle" ? (
          <circle
            key={i}
            cx="12"
            cy="12"
            r={s.r}
            fill={s.fill}
            stroke={s.stroke ? "currentColor" : "none"}
          />
        ) : (
          <path key={i} d={s.d} fill={s.fill} stroke="none" />
        ),
      )}
    </svg>
  );
}

export type EcosystemGlyphProps = IconSvgProps & {
  ecosystem: EcosystemId;
  size?: 12 | 16 | 20;
};

/**
 * Ecosystem mark: one filled simple-icons path in a 24-unit box, always decorative (the tile names
 * the ecosystem, ECO-04). @internal: only `ecosystem-tile` may import it (ICN-08). An id outside the
 * 13 renders the `package` glyph, never letters (ECO-07, G-86).
 */
export function EcosystemGlyph({
  ecosystem,
  size = 16,
  className,
  style,
  ...rest
}: EcosystemGlyphProps) {
  if (!isEcosystemId(ecosystem))
    return (
      <Icon name="package" size={size} className={className} style={style} />
    );
  return (
    <svg
      {...rest}
      aria-hidden="true"
      focusable="false"
      data-slot="icon"
      data-size={size}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="currentColor"
      className={cn(svgBase, className)}
      style={style}
    >
      <path d={ECOSYSTEMS[ecosystem].path} />
    </svg>
  );
}
