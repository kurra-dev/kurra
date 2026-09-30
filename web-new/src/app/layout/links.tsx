import type { MouseEvent } from "react";

import type { ShellLinkRenderProps } from "@/components/shell";

import { isAppHref, useNavigateToHref } from "./navigate";

const plainClick = (e: MouseEvent) =>
  e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;

/** An anchor that is a router link inside this app and a plain (full navigation) link everywhere else. */
export function AppLink({
  href,
  onClick,
  locked,
  ...rest
}: ShellLinkRenderProps & { locked?: boolean }) {
  const navigate = useNavigateToHref();
  return (
    <a
      {...rest}
      href={href}
      data-locked={locked ? "true" : undefined}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || !plainClick(event)) return;
        if (rest.target && rest.target !== "_self") return;
        if (!isAppHref(href)) return;
        event.preventDefault();
        navigate(href);
      }}
    />
  );
}
