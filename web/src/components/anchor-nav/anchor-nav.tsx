import { Slot } from "@radix-ui/react-slot";
import {
  createElement,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";

import { Icon } from "@/components/icon";
import {
  findNamedContainer,
  useContainerWidth,
  useControllableState,
  useMergedRef,
  useReducedMotion,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { ANCHOR_WIDE_FROM, pickCurrentSection } from "./anchor-spy";
import {
  AnchorNavItem,
  AnchorNavLabel,
  AnchorNavLink,
  AnchorNavList,
  AnchorNavSkeletonLink,
  type AnchorNavRenderLink,
} from "./anchor-nav-parts";
import {
  useAnchorNavMessages,
  type AnchorNavMessages,
} from "./anchor-nav.messages";
import {
  anchorNarrow,
  anchorRailWide,
  anchorRoot,
  anchorTargetClass,
  anchorTriggerBox,
} from "./anchor-nav.variants";

export type {
  AnchorNavRenderLink,
  AnchorNavLinkRenderProps,
} from "./anchor-nav-parts";

export type AnchorItem = { id: string; label: string; hidden?: boolean };

export type AnchorNavProps = Omit<
  ComponentProps<"nav">,
  "children" | "aria-label" | "aria-labelledby" | "defaultValue"
> & {
  items: readonly [
    AnchorItem,
    AnchorItem,
    AnchorItem,
    AnchorItem,
    ...AnchorItem[],
  ];
  status?: "ready" | "loading";
  loadingCount?: number;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  scrollContainer?: RefObject<HTMLElement | null>;
  onNavigateHash?: (id: string) => void;
  onCurrentChange?: (id: string | null) => void;
  renderLink?: AnchorNavRenderLink;
  messages?: Partial<AnchorNavMessages>;
};

const MAX_ITEMS = 8;

/** The nearest ancestor that scrolls vertically (an app shell's main panel), or null for the document. */
function scrollingAncestor(el: HTMLElement | null): HTMLElement | null {
  for (let node = el?.parentElement; node; node = node.parentElement) {
    if (node === node.ownerDocument.body) return null;
    if (/(auto|scroll)/.test(getComputedStyle(node).overflowY)) return node;
  }
  return null;
}

/** What is stuck over the top of the scroll box: its top border and the scroll padding a sticky header sets. */
function stickyInset(root: HTMLElement | null): number {
  if (!root) return 0;
  const cs = getComputedStyle(root);
  return (
    (parseFloat(cs.borderTopWidth) || 0) +
    (parseFloat(cs.scrollPaddingTop) || 0)
  );
}

/**
 * A page header that condenses into a sticky bar once the page scrolls is not there when the scroll starts, so the
 * heading lands under it. When the scroll ends, move the heading back out from under whatever is stuck by then.
 * Returns a cancel, called when the list unmounts so nothing runs against a page that has gone.
 */
function clearUnderSticky(
  target: HTMLElement,
  root: HTMLElement | null,
): () => void {
  const scroller: HTMLElement | Window = root ?? window;
  let done = false;
  let raf = 0;
  // Where scrollend is missing, or nothing scrolled.
  const timer = setTimeout(settle, 800);
  scroller.addEventListener("scrollend", settle, { once: true });
  function detach() {
    done = true;
    clearTimeout(timer);
    scroller.removeEventListener("scrollend", settle);
  }
  function settle() {
    if (done) return;
    detach();
    raf = requestAnimationFrame(() => {
      raf = 0;
      const top = root?.getBoundingClientRect().top ?? 0;
      const want =
        top +
        stickyInset(root) +
        (parseFloat(getComputedStyle(target).scrollMarginTop) || 0);
      const off = target.getBoundingClientRect().top - want;
      if (off < -1) scroller.scrollBy({ top: off });
    });
  }
  return () => {
    if (!done) detach();
    if (raf) cancelAnimationFrame(raf);
  };
}

let mounted = 0;

export function AnchorNav({
  items,
  status = "ready",
  loadingCount,
  open,
  defaultOpen,
  onOpenChange,
  scrollContainer,
  onNavigateHash,
  onCurrentChange,
  renderLink,
  messages,
  className,
  style,
  ref,
  ...rest
}: AnchorNavProps) {
  const defaults = useAnchorNavMessages();
  const label = messages?.label ?? defaults.label;
  const listId = useId();
  const own = useRef<HTMLElement | null>(null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const { ref: widthRef, width } = useContainerWidth("vp");
  const merged = useMergedRef<HTMLElement>(own, widthRef, ref);
  const reduced = useReducedMotion();
  // Measured before first paint so the narrow form never flashes wide (no layout shift).
  const [pre, setPre] = useState<number | null>(null);
  useLayoutEffect(() => {
    const vp = findNamedContainer(own.current, "vp");
    if (!vp) return;
    const cs = getComputedStyle(vp);
    const inset = [
      cs.paddingLeft,
      cs.paddingRight,
      cs.borderLeftWidth,
      cs.borderRightWidth,
    ]
      .map((v) => parseFloat(v) || 0)
      .reduce((a, b) => a + b, 0);
    const w = vp.getBoundingClientRect().width - inset;
    if (w > 0) setPre(w);
  }, []);
  const known = width ?? pre;
  const narrow = known !== null && known < ANCHOR_WIDE_FROM;
  const loading = status === "loading";

  const visible = items.filter((i) => !i.hidden);
  const idsKey = visible.map((i) => i.id).join("\n");
  const [current, setCurrent] = useState<string | null>(visible[0]?.id ?? null);
  const currentRef = useRef(current);
  const onCurrentRef = useRef(onCurrentChange);
  onCurrentRef.current = onCurrentChange;

  const pick = useCallback((id: string | null) => {
    if (id === currentRef.current) return;
    currentRef.current = id;
    setCurrent(id);
    onCurrentRef.current?.(id);
  }, []);

  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- a name for dev errors, not copy
    name: "AnchorNav open",
  });

  // Dev warnings: count, second list, dialog host, labels and targets (ANC-01, ANC-05).
  useEffect(() => {
    mounted += 1;
    if (mounted > 1)
      warnOnce("anchor-second", "Only one anchor list per page (ANC-05).");
    if (own.current?.closest('[role="dialog"]'))
      warnOnce(
        "anchor-dialog",
        "An anchor list does not belong in a dialog or drawer (ANC-05).",
      );
    return () => {
      mounted -= 1;
    };
  }, []);
  const cancelSettle = useRef<(() => void) | null>(null);
  useEffect(() => () => cancelSettle.current?.(), []);
  useEffect(() => {
    if (items.length > MAX_ITEMS)
      warnOnce(
        "anchor-count",
        "An anchor list takes 4 to 8 sections (ANC-01).",
      );
  }, [items.length]);
  useEffect(() => {
    if (loading) return;
    const doc = own.current?.ownerDocument ?? document;
    for (const item of visible) {
      const target = doc.getElementById(item.id);
      if (!target) {
        warnOnce(
          `anchor-missing:${item.id}`,
          `No element has the id "${item.id}" for its anchor link (ANC-01).`,
        );
      } else if ((target.textContent ?? "").trim() !== item.label) {
        warnOnce(
          `anchor-label:${item.id}`,
          `The link "${item.label}" must equal its section heading text (ANC-01).`,
        );
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- idsKey and labels stand for `visible`
  }, [idsKey, loading, visible.map((i) => i.label).join("\n")]);

  // Scroll spy: an observer on the headings wakes it, positions decide (root is never assumed to be window).
  useEffect(() => {
    if (loading || typeof IntersectionObserver === "undefined") return;
    const doc = own.current?.ownerDocument ?? document;
    const targets = visible
      .map((i) => ({ id: i.id, el: doc.getElementById(i.id) }))
      .filter((t): t is { id: string; el: HTMLElement } => t.el !== null);
    if (targets.length === 0) return;
    const rootEl = scrollContainer?.current ?? scrollingAncestor(own.current);
    const offset =
      parseFloat(getComputedStyle(targets[0]!.el).scrollMarginTop) || 0;
    let raf = 0;
    const compute = () => {
      raf = 0;
      const rootRect = rootEl?.getBoundingClientRect();
      const rootTop = rootRect?.top ?? 0;
      const tops = targets.map((t) => ({
        id: t.id,
        top: t.el.getBoundingClientRect().top - rootTop,
      }));
      let next =
        pickCurrentSection(tops, stickyInset(rootEl) + offset + 1) ??
        targets[0]!.id;
      const scroller = rootEl ?? doc.scrollingElement;
      const viewH = rootEl ? rootEl.clientHeight : window.innerHeight;
      if (
        scroller &&
        scroller.scrollTop > 0 &&
        scroller.scrollTop + viewH >= scroller.scrollHeight - 1
      ) {
        const shown = tops.filter((t) => t.top < viewH);
        next = shown[shown.length - 1]?.id ?? next;
      }
      pick(next);
    };
    const schedule = () => {
      if (!raf) raf = requestAnimationFrame(compute);
    };
    const io = new IntersectionObserver(schedule, {
      root: rootEl,
      rootMargin: `-${offset}px 0px 0px 0px`,
      threshold: [0, 1],
    });
    targets.forEach((t) => io.observe(t.el));
    // A sticky header that grows while scrolling moves the line the observer was given, so scrolling wakes it too.
    const scrollTarget: HTMLElement | Window = rootEl ?? window;
    scrollTarget.addEventListener("scroll", schedule, { passive: true });
    schedule();
    return () => {
      io.disconnect();
      scrollTarget.removeEventListener("scroll", schedule);
      if (raf) cancelAnimationFrame(raf);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- idsKey stands for `visible`
  }, [idsKey, loading, scrollContainer, pick]);

  const activate = (id: string) => (event: MouseEvent<HTMLAnchorElement>) => {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    )
      return;
    event.preventDefault();
    const doc = own.current?.ownerDocument ?? document;
    const target = doc.getElementById(id);
    if (target) {
      if (!target.hasAttribute("tabindex")) {
        target.setAttribute("tabindex", "-1");
        warnOnce(
          "anchor-tabindex",
          "Render section headings through AnchorTarget so they can take focus (ANC-03).",
        );
      }
      target.scrollIntoView({
        behavior: reduced ? "auto" : "smooth",
        block: "start",
      });
      target.focus({ preventScroll: true });
      cancelSettle.current?.();
      cancelSettle.current = clearUnderSticky(
        target,
        scrollContainer?.current ?? scrollingAncestor(own.current),
      );
    }
    if (onNavigateHash) onNavigateHash(id);
    else history.replaceState(null, "", `#${id}`);
    pick(id);
    if (narrow) setOpen(false);
  };

  const closeOnEscape = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== "Escape" || !narrow || !isOpen) return;
    event.stopPropagation();
    setOpen(false);
    trigger.current?.focus();
  };

  const skeletons = loading && loadingCount ? loadingCount : 0;
  const showList = !loading || skeletons > 0;
  const listHidden = narrow && !isOpen;

  return (
    <nav
      {...rest}
      ref={merged}
      aria-label={label}
      aria-busy={loading ? "true" : undefined}
      data-slot="anchor-nav"
      data-loading={loading ? "" : undefined}
      data-form={narrow ? "narrow" : "wide"}
      className={cn(
        anchorRoot,
        narrow ? anchorNarrow : `sticky ${anchorRailWide}`,
        className,
      )}
      style={style}
      onKeyDown={(e) => {
        rest.onKeyDown?.(e);
        closeOnEscape(e);
      }}
    >
      {narrow ? (
        <button
          ref={trigger}
          type="button"
          data-slot="anchor-nav-trigger"
          data-state={isOpen ? "open" : "closed"}
          aria-expanded={isOpen}
          aria-controls={listId}
          className={anchorTriggerBox}
          onClick={() => setOpen(!isOpen)}
        >
          <Icon name={isOpen ? "chevron-up" : "chevron-down"} size={16} />
          {label}
        </button>
      ) : (
        <AnchorNavLabel>{label}</AnchorNavLabel>
      )}
      {showList ? (
        <AnchorNavList
          id={listId}
          data-state={narrow ? (isOpen ? "open" : "closed") : undefined}
          hidden={listHidden}
          plain={narrow}
        >
          {loading
            ? Array.from({ length: skeletons }, (_, i) => (
                <AnchorNavSkeletonLink key={i} index={i} />
              ))
            : visible.map((item) => (
                <AnchorNavItem key={item.id}>
                  <AnchorNavLink
                    href={`#${item.id}`}
                    label={item.label}
                    current={item.id === current}
                    renderLink={renderLink}
                    onClick={activate(item.id)}
                  />
                </AnchorNavItem>
              ))}
        </AnchorNavList>
      ) : null}
    </nav>
  );
}

export type AnchorTargetProps = ComponentProps<"h2"> & {
  id: string;
  level?: 1 | 2 | 3 | 4 | 5 | 6;
  asChild?: boolean;
};

export function AnchorTarget({
  level = 2,
  asChild = false,
  className,
  ...rest
}: AnchorTargetProps): ReactNode {
  const props = {
    tabIndex: -1,
    "data-slot": "anchor-target",
    ...rest,
    className: cn(anchorTargetClass, className),
  };
  if (asChild) return <Slot {...props} />;
  return createElement(`h${level}`, props);
}
