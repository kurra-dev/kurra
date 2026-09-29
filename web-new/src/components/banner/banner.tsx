import {
  useEffect,
  useId,
  useRef,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { Icon, type IconName } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Link } from "@/components/link";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { bannerMessages, type BannerMessages } from "./banner.messages";
import {
  bannerGlyphVariants,
  bannerSlots,
  bannerVariants,
} from "./banner.variants";

export type BannerTone = "info" | "warning" | "error";
export type BannerInsertion = "static" | "dynamic";
export type BannerRole = "region" | "status" | "alert";

export type BannerAction = { readonly label: string } & (
  | {
      readonly href: string;
      readonly onClick?: (event: MouseEvent<HTMLElement>) => void;
    }
  | { readonly href?: undefined; readonly onClick: () => void }
);
export type BannerMore = { readonly count: number } & (
  | { readonly href: string; readonly onClick?: never }
  | { readonly href?: undefined; readonly onClick: () => void }
);

type BannerBaseProps = Omit<
  ComponentProps<"div">,
  "role" | "title" | "children" | "onClick"
> & {
  /** Organization or tenant the condition applies to (BNR-05). */
  scope: string;
  title?: ReactNode;
  children: ReactNode;
  insertion?: BannerInsertion;
  action?: BannerAction;
  more?: BannerMore;
  messages?: Partial<BannerMessages>;
};

export type BannerProps = BannerBaseProps &
  (
    | {
        tone?: "info" | "warning";
        onDismiss?: undefined;
        dismissName?: undefined;
      }
    | { tone?: "info" | "warning"; onDismiss: () => void; dismissName: string }
    | { tone: "error"; onDismiss?: never; dismissName?: never }
  );

export type BannerCandidate = {
  readonly id: string;
  readonly tone: BannerTone;
};

const RANK: Record<BannerTone, number> = { error: 2, warning: 1, info: 0 };

/** Pure (BNR-01). Severity error over warning over info; ties keep the earliest. */
export function mergeBanners<T extends BannerCandidate>(
  items: readonly T[],
): { readonly primary: T | null; readonly extraCount: number } {
  let primary: T | null = null;
  for (const item of items) {
    if (primary === null || RANK[item.tone] > RANK[primary.tone])
      primary = item;
  }
  return { primary, extraCount: Math.max(0, items.length - 1) };
}

/** Pure (BNR-07). */
export function bannerRole(
  tone: BannerTone,
  insertion: BannerInsertion,
): BannerRole {
  if (insertion === "static") return "region";
  return tone === "error" ? "alert" : "status";
}

const GLYPH: Record<BannerTone, IconName> = {
  info: "info",
  warning: "warning",
  error: "error",
};

/** A persistent page-level message. One per page region; the consumer places it and removes it. */
export function Banner({
  tone = "info",
  insertion = "static",
  scope,
  title,
  children,
  action,
  more,
  onDismiss,
  dismissName,
  messages,
  className,
  ref,
  ...rest
}: BannerProps) {
  const own = useRef<HTMLElement | null>(null);
  const merged = useMergedRef<HTMLElement>(own, ref);
  const messageId = useId();
  const copy = { ...bannerMessages, ...messages };
  const role = bannerRole(tone, insertion);
  const label =
    tone === "info"
      ? copy.infoLabel
      : tone === "warning"
        ? copy.warningLabel
        : copy.criticalLabel;

  useEffect(() => {
    const el = own.current;
    if (!el || !import.meta.env.DEV) return;
    const region = el.closest("main, [data-banner-region]");
    if (region && region.querySelectorAll('[data-slot="banner"]').length > 1) {
      warnOnce(
        "banner-region",
        "More than one Banner in a page region; merge them with mergeBanners (BNR-01).",
      );
    }
  });

  const props = {
    ...rest,
    "data-slot": "banner",
    "data-tone": tone,
    className: cn(bannerVariants({ tone }), className),
    ref: merged as never,
  };
  const body = (
    <>
      <span data-slot="banner-glyph" className={bannerGlyphVariants({ tone })}>
        <Icon name={GLYPH[tone]} />
      </span>
      <div
        id={messageId}
        data-slot="banner-message"
        className={bannerSlots.message}
      >
        <span>
          <span
            data-slot={title ? "banner-title" : "banner-label"}
            className={bannerSlots.lead}
          >
            {title ?? label}
          </span>{" "}
          {title ? (
            <span data-slot="banner-label" className="sr-only">
              {label}.{" "}
            </span>
          ) : null}
          <span data-slot="banner-scope" className="sr-only">
            {scope}.{" "}
          </span>
          {children}
          {more ? (
            <>
              {" "}
              {more.href !== undefined ? (
                <Link data-slot="banner-more" href={more.href}>
                  {copy.moreLabel(more.count)}
                </Link>
              ) : (
                <Link data-slot="banner-more" asChild href={undefined}>
                  <button type="button" onClick={more.onClick}>
                    {copy.moreLabel(more.count)}
                  </button>
                </Link>
              )}
            </>
          ) : null}
        </span>
      </div>
      {action ? (
        <span data-slot="banner-action" className={bannerSlots.action}>
          {action.href !== undefined ? (
            <Button asChild>
              <a href={action.href} onClick={action.onClick}>
                {action.label}
              </a>
            </Button>
          ) : (
            <Button onClick={action.onClick}>{action.label}</Button>
          )}
        </span>
      ) : null}
      {onDismiss && tone !== "error" ? (
        <span data-slot="banner-dismiss" className={bannerSlots.dismiss}>
          <IconButton
            aria-label={copy.dismissLabel(dismissName ?? "")}
            aria-describedby={messageId}
            onClick={() => onDismiss()}
            className="size-6 pointer-coarse:size-11"
          >
            <Icon name="close" />
          </IconButton>
        </span>
      ) : null}
    </>
  );

  if (role === "region") {
    return (
      <section {...props} aria-labelledby={messageId}>
        {body}
      </section>
    );
  }
  return (
    <div {...props} role={role}>
      {body}
    </div>
  );
}
