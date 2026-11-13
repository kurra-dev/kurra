import * as RadixTabs from "@radix-ui/react-tabs";
import { Slot } from "@radix-ui/react-slot";
import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";

import { useMergedRef, useUnavailable, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { CountBadge } from "../count-badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "../dropdown-menu";
import { Icon } from "../icon";
import { Skeleton } from "../skeleton";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  UnavailableTooltip,
} from "../tooltip";
import { useTabsMessages, type TabsMessages } from "./tabs.messages";
import { hiddenCountFor, MAX_TABS, partitionTabs } from "./tabs.model";
import type {
  TabItem,
  TabsContentProps,
  TabsLinkProps,
  TabsListProps,
  TabsPageProps,
  TabsPanelProps,
  TabsProps,
  TabsRenderLink,
  TabsTriggerProps,
} from "./tabs.types";
import { tabClass, tabsVariants } from "./tabs.variants";

/** TAB-10: a bar inside a tab panel. */
const InsideContentCtx = createContext(false);

type PanelRegistry = {
  unavailable: RefObject<Set<string>>;
  triggers: RefObject<Set<string>>;
  contents: RefObject<Set<string>>;
  messages: TabsMessages;
};
const PanelCtx = createContext<PanelRegistry | null>(null);

function usePanel(part: string): PanelRegistry {
  const ctx = useContext(PanelCtx);
  if (!ctx)
    throw new Error(`${part} must be used inside <Tabs variant="panel">.`);
  return ctx;
}

const textOf = (node: ReactNode): string => {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  return "";
};

function accessibleName(
  label: string,
  count: TabItem["count"],
  attention: boolean | undefined,
  locked: boolean,
  msg: TabsMessages,
): string | undefined {
  if (!label) return undefined;
  if (locked) return msg.lockedName(label);
  if (typeof count === "number" && count > 0) {
    return attention
      ? msg.attentionName(label, count)
      : msg.tabName(label, count);
  }
  return undefined;
}

function useTabWarnings(id: string, attention: boolean | undefined) {
  useEffect(() => {
    if (attention && id !== "governance") {
      warnOnce(
        "tabs:attention",
        "The attention count belongs to the Governance tab only (TAB-08).",
      );
    }
  }, [id, attention]);
}

function TabCount({ count, attention }: Pick<TabItem, "count" | "attention">) {
  if (count === "loading") {
    return (
      <Skeleton variant="pill" className="h-count size-[var(--count-h)]" />
    );
  }
  if (typeof count !== "number" || count <= 0) return null;
  return attention ? (
    <CountBadge
      variant="attention"
      count={count}
      className="gap-1 pad-chip bg-bg-subtle"
    />
  ) : (
    <CountBadge count={count} />
  );
}

function TabBody({
  children,
  count,
  attention,
  locked,
}: Pick<TabItem, "count" | "attention"> & {
  children: ReactNode;
  locked: boolean;
}) {
  return (
    <>
      {locked ? <Icon name="lock" size={12} /> : null}
      {children}
      {/* Separates the label from the count in the visible text (WCAG 2.5.3). */}
      {typeof count === "number" && count > 0 ? " " : null}
      <TabCount count={count} attention={attention} />
    </>
  );
}

function withTooltip(
  reason: string | undefined,
  el: ReactElement,
): ReactElement {
  return reason ? (
    <UnavailableTooltip reason={reason} side="bottom">
      {el}
    </UnavailableTooltip>
  ) : (
    el
  );
}

/** Content-box width of the element, measured after layout so the first paint is right (CC-58). */
function useOwnWidth(ref: RefObject<HTMLElement | null>): number | null {
  const [width, setWidth] = useState<number | null>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const own = () => {
      const cs = getComputedStyle(el);
      return (
        el.clientWidth -
        (parseFloat(cs.paddingLeft) || 0) -
        (parseFloat(cs.paddingRight) || 0)
      );
    };
    const apply = (w: number) => setWidth(w > 0 ? w : null);
    apply(own());
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1];
      apply(
        entry?.contentBoxSize?.[0]?.inlineSize ??
          entry?.contentRect?.width ??
          own(),
      );
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [ref]);
  return width;
}

type LinkImplProps = TabsLinkProps & {
  renderLink?: TabsRenderLink;
  messages?: Partial<TabsMessages>;
};

function LinkImpl({
  count,
  attention,
  unavailable,
  locked,
  current,
  asChild,
  renderLink,
  messages,
  className,
  children,
  onClick,
  href,
  ...rest
}: LinkImplProps) {
  const u = useUnavailable(unavailable);
  const msg = { ...useTabsMessages(), ...messages };
  const name = accessibleName(
    textOf(children),
    count,
    attention,
    !!locked,
    msg,
  );
  const props = {
    "aria-label": name,
    ...rest,
    href,
    "data-slot": "tabs-link",
    "aria-current": current ? ("page" as const) : undefined,
    "data-selected": current ? "" : undefined,
    ...u.attrs,
    className: cn(tabClass, className),
    onClick: (event: MouseEvent<HTMLAnchorElement>) => {
      onClick?.(event);
      u.block(event);
    },
  };
  let el: ReactElement;
  if (asChild) {
    el = <Slot {...props}>{children}</Slot>;
  } else {
    const body = (
      <TabBody count={count} attention={attention} locked={!!locked}>
        {children}
      </TabBody>
    );
    el = renderLink ? (
      renderLink({ ...props, href: href ?? "", children: body })
    ) : (
      <a {...props}>{body}</a>
    );
  }
  return withTooltip(u.reason, el);
}

/** Manual page-tab composition; no More menu (use `Tabs` with `items` for overflow). */
export function TabsLink(props: TabsLinkProps) {
  return <LinkImpl {...props} />;
}

function MoreMenu({
  items,
  renderLink,
  msg,
}: {
  items: readonly TabItem[];
  renderLink: TabsRenderLink | undefined;
  msg: TabsMessages;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          data-slot="tabs-more"
          aria-label={msg.moreLabel(items.length)}
          className={tabClass}
        >
          {msg.more}
          <Icon name="chevron-down" size={12} />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {items.map((item) => {
          const reason = item.unavailable?.reason;
          const props = {
            href: item.href,
            "data-slot": "tabs-menu-link",
            children: (
              <>
                {item.locked ? <Icon name="lock" size={12} /> : null}
                {item.label}
                <span className="ms-auto">
                  <TabCount count={item.count} attention={item.attention} />
                </span>
              </>
            ),
          };
          return (
            <DropdownMenuItem
              key={item.id}
              asChild
              unavailable={
                item.unavailable
                  ? { reason: typeof reason === "string" ? reason : "" }
                  : undefined
              }
            >
              {renderLink ? renderLink(props) : <a {...props} />}
            </DropdownMenuItem>
          );
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function TabsPage({
  variant: _variant,
  items,
  current = null,
  renderLink,
  messages,
  className,
  style,
  ref,
  ...rest
}: TabsPageProps) {
  void _variant;
  const msg = { ...useTabsMessages(), ...messages };
  const own = useRef<HTMLElement>(null);
  const merged = useMergedRef<HTMLElement>(own, ref);
  const width = useOwnWidth(own);
  const inside = useContext(InsideContentCtx);
  const shown = items.filter((item) => !item.hidden);

  useEffect(() => {
    if (inside) {
      warnOnce("tabs:nested", "A tab bar inside a tab panel (TAB-10, G-74).");
    }
  }, [inside]);
  useEffect(() => {
    if (shown.length > MAX_TABS) {
      warnOnce("tabs:max", `A bar holds at most ${MAX_TABS} tabs (TAB-03).`);
    }
  }, [shown.length]);
  useEffect(() => {
    for (const item of shown) {
      if (item.label.length > 24 || item.label.split(/\s+/).length > 3) {
        warnOnce(
          `tabs:label:${item.id}`,
          `Tab label "${item.label}" is over 3 words or 24 characters (TAB-04).`,
        );
      }
      if (item.attention && item.id !== "governance") {
        warnOnce(
          "tabs:attention",
          "The attention count belongs to the Governance tab only (TAB-08).",
        );
      }
    }
  });

  // The thresholds decide first; if the bar still does not fit (long labels), move one more
  // tab at a time so it never scrolls or truncates (TAB-06). `extra` is per width and item set.
  const inner = useRef<HTMLDivElement>(null);
  const fitKey = `${width}|${shown.map((item) => item.id).join(",")}`;
  const [fit, setFit] = useState({ key: fitKey, extra: 0 });
  const extra = fit.key === fitKey ? fit.extra : 0;
  const base = hiddenCountFor(width, shown.length);
  const hiddenCount = Math.min(base + extra, Math.max(shown.length - 2, 0));
  useLayoutEffect(() => {
    const el = inner.current;
    if (
      el &&
      el.scrollWidth > el.clientWidth + 0.5 &&
      base + extra < shown.length - 2
    ) {
      setFit({ key: fitKey, extra: extra + 1 });
    }
  });

  const { visible, overflow } = partitionTabs(
    shown.map((item) => item.id),
    current,
    hiddenCount,
  );
  const byId = new Map(shown.map((item) => [item.id, item]));
  const pick = (id: string) => byId.get(id)!;

  return (
    <nav
      {...rest}
      ref={merged}
      data-slot="tabs"
      data-variant="page"
      data-orientation="horizontal"
      data-overflowing={overflow.length > 0 ? "" : undefined}
      className={cn("@container/x-tabs w-full", className)}
      style={style}
    >
      <div
        ref={inner}
        data-slot="tabs-inner"
        className={tabsVariants({ variant: "page" })}
      >
        {visible.map((id) => {
          const item = pick(id);
          return (
            <LinkImpl
              key={item.id}
              href={item.href}
              current={item.id === current}
              count={item.count}
              attention={item.attention}
              unavailable={item.unavailable}
              locked={item.locked}
              renderLink={renderLink}
              messages={messages}
            >
              {item.label}
            </LinkImpl>
          );
        })}
        {overflow.length > 0 ? (
          <MoreMenu
            items={overflow.map(pick)}
            renderLink={renderLink}
            msg={msg}
          />
        ) : null}
      </div>
    </nav>
  );
}

function TabsPanel({
  variant: _variant,
  value,
  onValueChange,
  activationMode = "automatic",
  messages,
  className,
  style,
  ref,
  ...rest
}: TabsPanelProps) {
  void _variant;
  const inside = useContext(InsideContentCtx);
  const defaults = useTabsMessages();
  const registry = useMemo<PanelRegistry>(
    () => ({
      unavailable: { current: new Set<string>() },
      triggers: { current: new Set<string>() },
      contents: { current: new Set<string>() },
      messages: { ...defaults, ...messages },
    }),
    [defaults, messages],
  );
  useEffect(() => {
    if (inside) {
      warnOnce("tabs:nested", "A tab bar inside a tab panel (TAB-10, G-74).");
    }
  }, [inside]);
  useEffect(() => {
    for (const v of registry.contents.current) {
      if (!registry.triggers.current.has(v)) {
        warnOnce(
          `tabs:orphan:${v}`,
          `TabsContent "${v}" has no matching TabsTrigger.`,
        );
      }
    }
  });
  return (
    <PanelCtx value={registry}>
      <RadixTabs.Root
        {...rest}
        ref={ref}
        value={value}
        activationMode={activationMode}
        // The unavailable guard: a change to an unavailable value never reaches the consumer.
        onValueChange={(next) => {
          if (registry.unavailable.current.has(next)) return;
          onValueChange(next);
        }}
        data-slot="tabs"
        data-variant="panel"
        className={className}
        style={style}
      />
    </PanelCtx>
  );
}

export function Tabs(props: TabsProps) {
  return props.variant === "panel" ? (
    <TabsPanel {...props} />
  ) : (
    <TabsPage {...props} />
  );
}

export function TabsList({ className, ref, ...rest }: TabsListProps) {
  return (
    <RadixTabs.List
      {...rest}
      ref={ref}
      data-slot="tabs-list"
      className={cn(tabsVariants({ variant: "panel" }), className)}
    />
  );
}

export function TabsTrigger({
  value,
  count,
  attention,
  unavailable,
  locked,
  asChild,
  className,
  children,
  onClick,
  onFocus,
  onBlur,
  ref,
  ...rest
}: TabsTriggerProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- a component name for dev errors, not copy
  const panel = usePanel("TabsTrigger");
  // Arrow keys move focus programmatically, which the tooltip's Tab gate ignores: the reason
  // opens on keyboard focus here, as well as on hover.
  const [tipHover, setTipHover] = useState(false);
  const [tipFocus, setTipFocus] = useState(false);
  const u = useUnavailable(unavailable);
  const blocked = u.blocked;
  useTabWarnings(value, attention);
  useLayoutEffect(() => {
    const { triggers, unavailable: set } = panel;
    triggers.current.add(value);
    if (blocked) set.current.add(value);
    return () => {
      triggers.current.delete(value);
      set.current.delete(value);
    };
  }, [panel, value, blocked]);

  const name = accessibleName(
    textOf(children),
    count,
    attention,
    !!locked,
    panel.messages,
  );
  const el = (
    <RadixTabs.Trigger
      aria-label={name}
      {...rest}
      ref={ref}
      value={value}
      asChild={asChild}
      data-slot="tabs-trigger"
      {...u.attrs}
      className={cn(tabClass, className)}
      onClick={(event) => {
        onClick?.(event);
        u.block(event);
      }}
      onFocus={(event) => {
        onFocus?.(event);
        if (u.reason)
          setTipFocus(event.currentTarget.matches(":focus-visible"));
      }}
      onBlur={(event) => {
        onBlur?.(event);
        setTipFocus(false);
      }}
    >
      {asChild ? (
        children
      ) : (
        <TabBody count={count} attention={attention} locked={!!locked}>
          {children}
        </TabBody>
      )}
    </RadixTabs.Trigger>
  );
  return u.reason ? (
    <Tooltip
      kind="explanation"
      describedBy="always"
      open={tipHover || tipFocus}
      onOpenChange={(open) => {
        setTipHover(open);
        if (!open) setTipFocus(false);
      }}
    >
      <TooltipTrigger>{el}</TooltipTrigger>
      <TooltipContent side="bottom">{u.reason}</TooltipContent>
    </Tooltip>
  ) : (
    el
  );
}

export function TabsContent({
  value,
  className,
  children,
  ref,
  ...rest
}: TabsContentProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- a component name for dev errors, not copy
  const panel = usePanel("TabsContent");
  useLayoutEffect(() => {
    const { contents } = panel;
    contents.current.add(value);
    return () => {
      contents.current.delete(value);
    };
  }, [panel, value]);
  return (
    <RadixTabs.Content
      {...rest}
      ref={ref}
      value={value}
      data-slot="tabs-content"
      className={cn("focus-ring", className)}
    >
      <InsideContentCtx value={true}>{children}</InsideContentCtx>
    </RadixTabs.Content>
  );
}
