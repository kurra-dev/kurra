import * as RadixAvatar from "@radix-ui/react-avatar";
import type { ComponentProps, ReactNode } from "react";

import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { UnavailableTooltip } from "@/components/tooltip";
import { useDelayedFlag } from "@/hooks";
import { cn } from "@/lib/utils";

import { initialsOf } from "./avatar.initials";
import { avatarMessages, type AvatarMessages } from "./avatar.messages";
import {
  GLYPH_CLASS,
  HIDE_THIRD,
  OVERFLOW_BY_LIMIT,
  OVERLAP,
  avatarButtonClasses,
  avatarVariants,
  skeletonShape,
  stackItem,
  type AvatarSize,
} from "./avatar.variants";

type AccessibleName =
  | { "aria-label": string; "aria-labelledby"?: never }
  | { "aria-labelledby": string; "aria-label"?: never };

type AvatarNaming =
  | { paired: true; "aria-label"?: never; "aria-labelledby"?: never }
  | ({ paired?: false } & AccessibleName);

export type AvatarProps = Omit<
  ComponentProps<"span">,
  "children" | "role" | "onClick"
> &
  AvatarNaming & {
    size?: AvatarSize;
    loading?: boolean;
    messages?: Partial<AvatarMessages>;
  } & (
    | { variant?: "human"; name: string; src?: string }
    | { variant: "machine"; name: string; src?: never }
    | { variant: "removed"; name?: never; src?: never }
  );

/** The shown skeleton, same box and shape as the avatar (also used by the states file). */
export function AvatarSkeleton({
  variant = "human",
  size = "sm",
}: {
  variant?: "human" | "machine" | "removed";
  size?: AvatarSize;
}) {
  return (
    <Skeleton
      variant="avatar"
      className={cn(
        skeletonShape[size],
        variant === "machine" &&
          (size === "xs" ? "rounded-sm" : "rounded-control"),
      )}
    />
  );
}

export function Avatar(props: AvatarProps) {
  const {
    variant = "human",
    size = "sm",
    loading = false,
    name,
    src,
    paired,
    messages,
    className,
    ref,
    ...rest
  } = props as Omit<AvatarProps, "variant" | "name" | "src"> & {
    variant?: "human" | "machine" | "removed";
    name?: string;
    src?: string;
  };
  const m = { ...avatarMessages, ...messages };
  const shown = useDelayedFlag(loading);

  if (loading) {
    return (
      <span
        data-slot="avatar"
        data-variant={variant}
        data-size={size}
        data-loading=""
        {...rest}
        ref={ref}
        aria-busy="true"
        className={cn("inline-flex shrink-0", skeletonShape[size], className)}
      >
        {shown && <AvatarSkeleton variant={variant} size={size} />}
        <span className="sr-only">{m.loadingLabel}</span>
      </span>
    );
  }

  const naming = paired
    ? { "aria-hidden": true as const }
    : { role: "img" as const };

  return (
    <RadixAvatar.Root
      data-slot="avatar"
      data-variant={variant}
      data-size={size}
      {...rest}
      {...naming}
      ref={ref}
      className={cn(avatarVariants({ variant, size }), className)}
    >
      {variant === "human" && src && (
        <RadixAvatar.Image
          data-slot="avatar-image"
          src={src}
          alt=""
          className="size-full object-cover"
        />
      )}
      <RadixAvatar.Fallback data-slot="avatar-fallback" className="contents">
        {variant === "human" ? (
          initialsOf(name ?? "")
        ) : (
          <Icon
            name={variant === "machine" ? "terminal" : "section-access"}
            size={12}
            className={GLYPH_CLASS[size]}
          />
        )}
      </RadixAvatar.Fallback>
    </RadixAvatar.Root>
  );
}

export type AvatarStackPerson = {
  id: string;
  name: string;
  variant?: "human" | "machine";
  src?: string;
};

export type AvatarStackProps = Omit<
  ComponentProps<"div">,
  "children" | "role"
> & {
  "aria-label": string;
  people: readonly AvatarStackPerson[];
  size?: "sm" | "lg";
  renderOverflow?: (ctx: {
    hidden: readonly AvatarStackPerson[];
    count: number;
    label: string;
  }) => ReactNode;
  messages?: Partial<AvatarMessages>;
};

const LIMITS = [3, 2] as const;

export function AvatarStack({
  people,
  size = "sm",
  renderOverflow,
  messages,
  className,
  ref,
  ...rest
}: AvatarStackProps) {
  const m = { ...avatarMessages, ...messages };
  // "5 reviewers" gives the noun "reviewers" for "Show 4 more reviewers".
  const noun = rest["aria-label"].replace(/^\s*\d+\s*/, "");
  const nameOf = (p: AvatarStackPerson) =>
    p.variant === "machine" ? `${m.machineKind}, ${p.name}` : p.name;

  return (
    <div
      data-slot="avatar-stack"
      data-size={size}
      {...rest}
      role="group"
      ref={ref}
      className={cn("inline-flex items-center", OVERLAP[size], className)}
    >
      {people
        .slice(0, 3)
        .map((p, i) =>
          p.variant === "machine" ? (
            <Avatar
              key={p.id}
              paired
              variant="machine"
              size={size === "lg" ? "lg" : "sm"}
              name={p.name}
              className={cn(stackItem, i === 2 && HIDE_THIRD)}
            />
          ) : (
            <Avatar
              key={p.id}
              paired
              size={size === "lg" ? "lg" : "sm"}
              name={p.name}
              src={p.src}
              className={cn(stackItem, i === 2 && HIDE_THIRD)}
            />
          ),
        )}
      {LIMITS.filter((limit) => people.length > limit).map((limit) => {
        const count = people.length - limit;
        const label = m.moreLabel(count, noun);
        return (
          <span
            key={limit}
            data-slot="avatar-overflow"
            data-limit={limit}
            className={cn(
              avatarVariants({ size: size === "lg" ? "lg" : "sm" }),
              stackItem,
              "relative grid-cols-[minmax(0,1fr)] grid-rows-[minmax(0,1fr)]",
              OVERFLOW_BY_LIMIT[limit],
            )}
          >
            <span aria-hidden="true" className="col-start-1 row-start-1">
              {m.moreText(count)}
            </span>
            {renderOverflow && (
              <span className="col-start-1 row-start-1 grid justify-self-center [&>*]:min-target [&>*]:pointer-coarse:min-target-touch [&>*]:rounded-[inherit]">
                {renderOverflow({
                  hidden: people.slice(limit),
                  count,
                  label,
                })}
              </span>
            )}
          </span>
        );
      })}
      <ul className="sr-only">
        {people.map((p) => (
          <li key={p.id}>{nameOf(p)}</li>
        ))}
      </ul>
    </div>
  );
}

export type AvatarButtonProps = Omit<
  ComponentProps<"button">,
  "type" | "children" | "aria-label" | "aria-labelledby"
> &
  AccessibleName & {
    name: string;
    src?: string;
    unavailable?: { reason: string };
    asChild?: boolean;
    messages?: Partial<AvatarMessages>;
  };

export function AvatarButton({
  name,
  src,
  unavailable,
  // asChild: a parent Trigger with asChild passes its props and ref here; they are spread onto the button.
  asChild,
  messages,
  className,
  onClick,
  ref,
  ...rest
}: AvatarButtonProps) {
  void asChild;
  const button = (
    <button
      data-slot="avatar-button"
      data-unavailable={unavailable ? "" : undefined}
      data-disabled={unavailable ? "" : undefined}
      {...rest}
      type="button"
      ref={ref}
      aria-disabled={unavailable ? true : undefined}
      onClick={(e: React.MouseEvent<HTMLButtonElement>) => {
        if (unavailable) {
          e.preventDefault();
          return;
        }
        onClick?.(e);
      }}
      className={cn(avatarButtonClasses, className)}
    >
      <Avatar paired size="lg" name={name} src={src} messages={messages} />
    </button>
  );
  return unavailable ? (
    <UnavailableTooltip reason={unavailable.reason}>
      {button}
    </UnavailableTooltip>
  ) : (
    button
  );
}
