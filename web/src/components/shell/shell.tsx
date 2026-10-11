import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
} from "react";

import { Drawer } from "@/components/drawer";
import {
  useOpenModalCount,
  useOverlayContainer,
  useShortcutGate,
} from "@/components/overlay-stack";
import { StickyScope } from "@/components/sticky-regions";
import {
  useControllableState,
  useElementContainerWidth,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { ShellInternalContext, type ShellInternal } from "./shell.context";
import { useShellMessages } from "./shell.messages";
import {
  CHORD_MS,
  CHORD_TARGET,
  DRAWER_BELOW,
  FULL_FROM,
  SECTION_ORDER,
  isGovernanceItem,
  landingHref,
  locateCurrent,
  parseCollapsed,
  parseExpanded,
  readStored,
  visibleSections,
  writeStored,
  type Chord,
} from "./shell.model";
import { ShellDrawer } from "./shell.drawer";
import { ShellFooter, ShellNavBody } from "./shell.nav";
import { ShellRail } from "./shell.rail";
import { ROVING_SELECTOR, moveFocus } from "./shell.roving";
import { ShellTopBar } from "./shell.top-bar";
import type {
  ShellMode,
  ShellProps,
  ShellRenderLink,
  ShellSectionId,
} from "./shell.types";
import {
  bodyClass,
  contentClass,
  contentInnerClass,
  menuClass,
  panelBodyClass,
  panelClass,
  rootClass,
  skipLinkClass,
} from "./shell.variants";

const defaultLink: ShellRenderLink = (props) => <a {...props} />;
const SHORT_BELOW = 500;

/** Dev checks of the data (SHL-03, SHL-06). */
function useDataChecks(sections: ShellProps["sections"]) {
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    const ids = sections.map((s) => s.id);
    const expected = SECTION_ORDER.filter((id) => ids.includes(id));
    if (
      new Set(ids).size !== ids.length ||
      ids.some((id, i) => id !== expected[i])
    ) {
      warnOnce(
        "shell:order",
        "Shell sections are Registry, Access, Compliance, Organization, in that order, each once (SHL-03).",
      );
    }
    for (const section of sections) {
      for (const item of section.items) {
        if (item.attention && !isGovernanceItem(item)) {
          warnOnce(
            `shell:attention:${item.id}`,
            `Only Governance carries an attention count; "${item.id}" does not (SHL-06).`,
          );
        }
      }
    }
  }, [sections]);
}

export function Shell({
  sections,
  searchHref,
  docsHref,
  logo,
  scope,
  account,
  help,
  banner,
  children,
  current = null,
  open: openProp,
  defaultOpen,
  onOpenChange,
  expanded: expandedProp,
  defaultExpanded,
  onExpandedChange,
  collapsed: collapsedProp,
  defaultCollapsed,
  onCollapsedChange,
  persistKey,
  hotkeys = true,
  mainId: mainIdProp,
  onNavigate,
  onOpenCommandPalette,
  onScopeChange,
  renderLink = defaultLink,
  messages: messagesProp,
  className,
  style,
  ref,
  ...rest
}: ShellProps) {
  const outer = useContext(ShellInternalContext);
  const defaultMessages = useShellMessages();
  const messages = useMemo(
    () => ({ ...defaultMessages, ...messagesProp }),
    [defaultMessages, messagesProp],
  );
  const visible = useMemo(() => visibleSections(sections), [sections]);
  useDataChecks(sections);

  const generated = useId();
  const mainId = mainIdProp ?? `shell-main-${generated.replace(/:/g, "")}`;

  // Root, width and mode: thresholds on `x-shell` content width, no viewport query (SHL-01, CC-62).
  const [rootEl, setRootEl] = useState<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(setRootEl, ref);
  const width = useElementContainerWidth(rootEl, "x-shell");

  // Expanded sections and the collapse choice: controlled or uncontrolled, remembered per person per device (SHL-07).
  const [storedExpanded] = useState(() =>
    readStored(persistKey, "expanded", parseExpanded),
  );
  const [storedCollapsed] = useState(() =>
    readStored(persistKey, "collapsed", parseCollapsed),
  );
  const [expanded, setExpandedRaw] = useControllableState<
    readonly ShellSectionId[]
  >({
    value: expandedProp,
    defaultValue: storedExpanded ?? defaultExpanded,
    fallback: SECTION_ORDER,
    onChange: onExpandedChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a warning
    name: "Shell expanded",
  });
  const [collapsedState, setCollapsedRaw] = useControllableState<boolean>({
    value: collapsedProp,
    defaultValue: storedCollapsed ?? defaultCollapsed,
    fallback: false,
    onChange: onCollapsedChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a warning
    name: "Shell collapsed",
  });
  const setExpanded = useCallback(
    (next: readonly ShellSectionId[]) => {
      writeStored(persistKey, "expanded", next);
      setExpandedRaw(next);
    },
    [persistKey, setExpandedRaw],
  );
  const setCollapsed = useCallback(
    (next: boolean) => {
      writeStored(persistKey, "collapsed", next);
      setCollapsedRaw(next);
    },
    [persistKey, setCollapsedRaw],
  );

  const mode: ShellMode =
    width !== null && width < DRAWER_BELOW
      ? "drawer"
      : width !== null && width < FULL_FROM
        ? "rail"
        : collapsedState
          ? "rail"
          : "full";
  const collapsed = collapsedState && (width === null || width >= FULL_FROM);

  // The phone drawer: closes silently when the width crosses 768 (no callback on resize).
  const drawerControlled = openProp !== undefined;
  const [drawerInner, setDrawerInner] = useState(defaultOpen ?? false);
  const drawerRequested = drawerControlled ? openProp : drawerInner;
  const drawerOpen = drawerRequested && mode === "drawer";
  const setDrawerOpen = useCallback(
    (next: boolean) => {
      if (!drawerControlled) setDrawerInner(next);
      onOpenChange?.(next);
    },
    [drawerControlled, onOpenChange],
  );
  useEffect(() => {
    if (
      width !== null &&
      mode !== "drawer" &&
      !drawerControlled &&
      drawerInner
    ) {
      setDrawerInner(false);
    }
  }, [width, mode, drawerControlled, drawerInner]);

  // SHL-05: the section holding the current page is open on load and whenever `current` moves into another section.
  const located = useMemo(
    () => locateCurrent(visible, current),
    [visible, current],
  );
  const expandedRef = useRef(expanded);
  useEffect(() => {
    expandedRef.current = expanded;
  });
  const currentSection = located?.sectionId ?? null;
  useEffect(() => {
    if (currentSection && !expandedRef.current.includes(currentSection)) {
      setExpanded([...expandedRef.current, currentSection]);
    }
    // Only when the current section changes, so a person can still collapse it afterwards.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentSection]);

  const setSectionOpen = useCallback(
    (id: ShellSectionId, open: boolean) => {
      const has = expandedRef.current.includes(id);
      if (open === has) return;
      const next = open
        ? SECTION_ORDER.filter(
            (s) => s === id || expandedRef.current.includes(s),
          )
        : expandedRef.current.filter((s) => s !== id);
      setExpanded(next);
    },
    [setExpanded],
  );

  // `data-short` on the page container and the overlay root (R-23): the layout viewport is under 500px tall.
  const panelRef = useRef<HTMLElement | null>(null);
  const overlayRoot = useOverlayContainer();
  useLayoutEffect(() => {
    const apply = () => {
      const short = window.innerHeight < SHORT_BELOW;
      for (const el of [panelRef.current, overlayRoot]) {
        if (!el) continue;
        if (short) el.setAttribute("data-short", "");
        else el.removeAttribute("data-short");
      }
    };
    apply();
    window.addEventListener("resize", apply);
    const observer =
      typeof ResizeObserver === "undefined" || !rootEl
        ? null
        : new ResizeObserver(apply);
    if (rootEl) observer?.observe(rootEl);
    return () => {
      window.removeEventListener("resize", apply);
      observer?.disconnect();
    };
  }, [overlayRoot, rootEl]);

  useLayoutEffect(() => {
    if (!import.meta.env.DEV || !rootEl) return;
    if (outer)
      throw new Error("Only one Shell may be mounted (SHL, placement).");
    if (rootEl.closest('[role="dialog"]')) {
      throw new Error(
        "Shell must not be rendered inside a dialog (SHL, placement).",
      );
    }
  }, [rootEl, outer]);

  const focusSearch = useCallback(() => {
    const field = panelRef.current?.querySelector<HTMLElement>(
      'input[type="search"]',
    );
    if (field) field.focus();
    else onNavigate?.(searchHref);
  }, [onNavigate, searchHref]);

  // Hotkeys (SHL-18): `/`, `g` chains and `[`. Ctrl or Cmd K belongs to the command palette.
  const gate = useShortcutGate();
  const modalCount = useOpenModalCount();
  const latest = useRef({
    visible,
    searchHref,
    onNavigate,
    focusSearch,
    gate,
    collapsed,
    width,
    setCollapsed,
    modalCount,
  });
  useEffect(() => {
    latest.current = {
      visible,
      searchHref,
      onNavigate,
      focusSearch,
      gate,
      collapsed,
      width,
      setCollapsed,
      modalCount,
    };
  });
  useEffect(() => {
    if (!hotkeys) return;
    let chord: ReturnType<typeof setTimeout> | null = null;
    const cancel = () => {
      if (chord) clearTimeout(chord);
      chord = null;
    };
    const onKeyDown = (event: KeyboardEvent) => {
      const s = latest.current;
      if (event.defaultPrevented || event.isComposing) return;
      if (event.ctrlKey || event.metaKey || event.altKey) {
        cancel();
        return;
      }
      const key = event.key;
      if (key.length !== 1) return;
      if (chord) {
        if (key === "Shift") return;
        cancel();
        const target = CHORD_TARGET[key.toLowerCase() as Chord];
        if (!target || s.gate(event, "sequence") !== "fire") return;
        const href =
          target === "search" ? s.searchHref : landingHref(s.visible, target);
        if (href) {
          event.preventDefault();
          s.onNavigate?.(href);
        }
        return;
      }
      if (key === "/") {
        if (s.gate(event, "single-key") !== "fire") return;
        event.preventDefault();
        s.focusSearch();
      } else if (key === "[") {
        if (s.gate(event, "single-key") !== "fire") return;
        if (s.width !== null && s.width < FULL_FROM) return;
        event.preventDefault();
        s.setCollapsed(!s.collapsed);
      } else if (key === "g") {
        if (s.gate(event, "sequence") !== "fire") return;
        chord = setTimeout(cancel, CHORD_MS);
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      cancel();
    };
  }, [hotkeys]);

  const onLinkActivate = useCallback(() => {
    if (drawerRequested && mode === "drawer") setDrawerOpen(false);
  }, [drawerRequested, mode, setDrawerOpen]);

  const value = useMemo<ShellInternal>(
    () => ({
      mode,
      drawerOpen,
      setDrawerOpen,
      collapsed,
      setCollapsed,
      messages,
      renderLink,
      sections: visible,
      current: located,
      searchCurrent: current === "search",
      searchHref,
      docsHref,
      logo,
      mainId,
      expanded,
      setSectionOpen,
      openCommandPalette: onOpenCommandPalette,
      focusSearch,
      onLinkActivate,
    }),
    [
      mode,
      drawerOpen,
      setDrawerOpen,
      collapsed,
      setCollapsed,
      messages,
      renderLink,
      visible,
      located,
      current,
      searchHref,
      docsHref,
      logo,
      mainId,
      expanded,
      setSectionOpen,
      onOpenCommandPalette,
      focusSearch,
      onLinkActivate,
    ],
  );

  const skip = (event: MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    const main = document.getElementById(mainId);
    main?.focus();
    main?.scrollIntoView?.({ block: "start" });
  };

  return (
    <ShellInternalContext.Provider value={value}>
      <Drawer open={drawerOpen} onOpenChange={setDrawerOpen}>
        <StickyScope
          {...rest}
          ref={merged}
          data-slot="shell"
          data-state={collapsed ? "closed" : "open"}
          className={cn(rootClass, className)}
          style={style}
        >
          <a
            href={`#${mainId}`}
            data-slot="shell-skip-link"
            className={skipLinkClass}
            onClick={skip}
          >
            {messages.skipLinkLabel}
          </a>
          <ShellTopBar
            logo={logo}
            scope={scope}
            account={account}
            help={help}
            onScopeChange={onScopeChange}
          />
          <div className={bodyClass}>
            <nav
              aria-label={messages.primaryNavLabel}
              data-slot="shell-menu"
              data-density="comfortable"
              className={menuClass}
              onKeyDown={(e) => moveFocus(e, e.currentTarget, ROVING_SELECTOR)}
            >
              <ShellNavBody />
              <ShellFooter collapsible />
            </nav>
            <ShellRail />
            <div data-slot="shell-content" className={contentClass}>
              <div className={contentInnerClass}>
                {banner}
                <main
                  ref={panelRef}
                  id={mainId}
                  tabIndex={-1}
                  data-slot="shell-panel"
                  className={panelClass}
                >
                  <div className={panelBodyClass}>{children}</div>
                </main>
              </div>
            </div>
          </div>
          <ShellDrawer />
        </StickyScope>
      </Drawer>
    </ShellInternalContext.Provider>
  );
}
