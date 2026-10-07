import type { ComponentProps, MouseEvent } from "react";

import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import type { ShellLinkRenderProps } from "@/components/shell";
import { cn } from "@/lib/utils";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";

import { useLayoutMessages } from "./layout.messages";
import { isAppHref, useNavigateToHref } from "./navigate";

const plainClick = (e: MouseEvent) =>
  e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;

/**
 * The shared Link for a page of this app: a plain click navigates through the router (no reload), a modified one
 * (new tab) follows the href.
 */
export function InAppLink({
  href,
  onClick,
  ...rest
}: Omit<ComponentProps<typeof Link>, "asChild" | "external" | "href"> & {
  href: string;
}) {
  const navigate = useNavigateToHref();
  return (
    <Link
      {...rest}
      href={href}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || !plainClick(event)) return;
        if (!isAppHref(href)) return;
        event.preventDefault();
        navigate(href);
      }}
    />
  );
}

/** An anchor that is a router link inside this app and a plain (full navigation) link everywhere else. */
export function AppLink({
  href,
  onClick,
  locked,
  ...rest
}: ShellLinkRenderProps & { locked?: { label: string; reason: string } }) {
  const navigate = useNavigateToHref();
  const m = useLayoutMessages();
  const anchor = (
    <a
      {...rest}
      className={cn("no-underline", rest.className)}
      href={href}
      data-locked={locked ? "true" : undefined}
      aria-label={locked ? m.lockedName(locked.label) : rest["aria-label"]}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || !plainClick(event)) return;
        if (rest.target && rest.target !== "_self") return;
        if (!isAppHref(href)) return;
        event.preventDefault();
        navigate(href);
      }}
    >
      {locked ? (
        // A destination locked by the plan stays reachable (its page shows the locked state, G-52): lock glyph
        // before the label, as the tab does, and the reason in a tooltip.
        <span className="inline-flex items-center gap-1.5">
          <Icon name="lock" size={12} />
          <span>{locked.label}</span>
        </span>
      ) : (
        rest.children
      )}
    </a>
  );
  if (!locked) return anchor;
  return (
    <Tooltip kind="explanation">
      <TooltipTrigger>{anchor}</TooltipTrigger>
      <TooltipContent side="right">{locked.reason}</TooltipContent>
    </Tooltip>
  );
}
