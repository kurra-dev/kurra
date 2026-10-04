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

import { useBannerMessages, type BannerMessages } from "./banner.messages";
import type { BannerInsertion, BannerTone } from "./banner.helpers";
import { bannerRole } from "./banner.helpers";
import {
  bannerGlyphVariants,
  bannerSlots,
  bannerVariants,
} from "./banner.variants";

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
  const copy = { ...useBannerMessages(), ...messages };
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
  // A string body keeps its gap spaces inside one text node, so the run shapes like plain text.
  const text = typeof children === "string";
  const lead = text ? null : " ";
  const tail = more && !text ? " " : null;
  // The period joins the lead text node: "Warning." shapes as one run, like the specimen.
  const lead0 = title ?? label;
  const titleText = typeof lead0 === "string" ? `${lead0}.` : [lead0, "."];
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
            {titleText}
          </span>
          {title ? (
            <span data-slot="banner-label" className="sr-only">
              {label}.{" "}
            </span>
          ) : null}
          <span data-slot="banner-scope" className="sr-only">
            {scope}.{" "}
          </span>
          {text ? ` ${children}${more ? " " : ""}` : [lead, children, tail]}
          {more ? (
            more.href !== undefined ? (
              <Link data-slot="banner-more" href={more.href}>
                {copy.moreLabel(more.count)}
              </Link>
            ) : (
              <Link data-slot="banner-more" asChild href={undefined}>
                <button type="button" onClick={more.onClick}>
                  {copy.moreLabel(more.count)}
                </button>
              </Link>
            )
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
