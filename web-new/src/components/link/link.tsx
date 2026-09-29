import { Slot } from "@radix-ui/react-slot";
import {
  useEffect,
  useRef,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  UnavailableTooltip,
} from "@/components/tooltip";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { linkMessages, type LinkMessages } from "./link.messages";
import { linkTruncate, linkVariants, type LinkVariants } from "./link.variants";

export type Unavailable = { reason: ReactNode };

type LinkCommonProps = Omit<
  ComponentProps<"a">,
  "children" | "color" | "as" | "size"
> &
  LinkVariants & {
    unavailable?: Unavailable;
    truncate?: boolean;
    mono?: boolean;
    messages?: Partial<LinkMessages>;
    children: ReactNode;
  };

export type LinkProps = LinkCommonProps &
  (
    | { asChild?: false; href: string; external?: boolean }
    | { asChild: true; href?: string; external?: never }
  );

const GENERIC_TEXT = /^(here|click here|more)$/i;

export function Link({
  variant = "inline",
  unavailable,
  truncate = false,
  mono = false,
  messages,
  asChild = false,
  external,
  href,
  target,
  rel,
  className,
  children,
  ref,
  onClick,
  onAuxClick,
  ...rest
}: LinkProps) {
  const own = useRef<HTMLAnchorElement | null>(null);
  const mergedRef = useMergedRef<HTMLAnchorElement>(own, ref);
  const blocked = unavailable !== undefined;
  const opensNew = external === true || target === "_blank";
  const text = messages?.opensInNewTab ?? linkMessages.opensInNewTab;

  useEffect(() => {
    if (href === undefined && !asChild) return;
    const bare = (href ?? "").trim();
    if (!asChild && bare === "") {
      warnOnce(
        "link-empty",
        "A link needs a destination; render an en dash instead (G-44).",
      );
    } else if (bare === "#" || /^javascript:/i.test(bare)) {
      warnOnce(
        "link-action",
        "A link is for navigation; use a button for an action (LNK-02).",
      );
    }
  }, [href, asChild]);

  useEffect(() => {
    if (typeof children === "string" && GENERIC_TEXT.test(children.trim())) {
      warnOnce(
        "link-text",
        'Link text must name the destination, never "here" or "more" (LNK-04).',
      );
    }
    if (truncate && typeof children !== "string") {
      warnOnce(
        "link-truncate",
        "A truncated link takes plain text so its tooltip can show the full value (LNK-07).",
      );
    }
  }, [children, truncate]);

  useEffect(() => {
    const el = own.current;
    if (!el) return;
    if (
      el.parentElement?.closest("a, button") ||
      el.querySelector("a, button")
    ) {
      warnOnce(
        "link-nested",
        "A link inside a button, or a button inside a link, is nested interactive content (LNK-08).",
      );
    }
  });

  const block = (event: MouseEvent<HTMLAnchorElement>) => {
    if (blocked) event.preventDefault();
    return blocked;
  };

  const props = {
    ...rest,
    ref: mergedRef,
    ...(href !== undefined ? { href } : {}),
    "data-slot": "link",
    "data-variant": variant,
    className: cn(
      linkVariants({ variant }),
      mono &&
        (variant === "identity" ? "font-mono! tabular-nums!" : "text-mono"),
      truncate && linkTruncate,
      className,
    ),
    ...(opensNew && !asChild
      ? { target: "_blank", rel: "noopener noreferrer" }
      : { target, rel }),
    ...(blocked
      ? {
          "aria-disabled": true as const,
          "data-disabled": "",
          "data-unavailable": "",
        }
      : {}),
    onClick: (event: MouseEvent<HTMLAnchorElement>) => {
      if (!block(event)) onClick?.(event);
    },
    onAuxClick: (event: MouseEvent<HTMLAnchorElement>) => {
      if (!block(event)) onAuxClick?.(event);
    },
  };

  const anchor = asChild ? (
    <Slot {...props}>{children}</Slot>
  ) : (
    <a {...props}>
      {children}
      {opensNew ? (
        <>
          <span data-slot="link-external-icon" className="contents">
            <Icon
              name="external-link"
              size={12}
              className="[margin-inline-start:2px]"
            />
          </span>
          <span className="sr-only" data-slot="link-external-text">
            {" "}
            {text}
          </span>
        </>
      ) : null}
    </a>
  );

  if (blocked) {
    return (
      <UnavailableTooltip reason={unavailable.reason as string}>
        {anchor}
      </UnavailableTooltip>
    );
  }
  if (truncate && typeof children === "string") {
    return (
      <Tooltip kind="truncated" route="detail">
        <TooltipTrigger>{anchor}</TooltipTrigger>
        <TooltipContent mono={mono}>{children}</TooltipContent>
      </Tooltip>
    );
  }
  return anchor;
}
