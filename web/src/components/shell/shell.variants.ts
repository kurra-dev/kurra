// Whole literals so Tailwind sees them. Modes are container thresholds on `x-shell` (SHL-01, CC-62): under 768 a
// drawer, 768 to 1279 the rail, 1280 and up the full menu or (root `data-state="closed"`) the rail.

const ring =
  "focus-visible:[outline:var(--focus-w)_solid_var(--brand)] focus-visible:[outline-offset:0] forced-colors:focus-visible:[outline-color:Highlight]";

// The shell is exactly the window: the top bar and the menu stay put and the content panel is the one scroller.
// --x-topbar-h keeps the top bar's height for sizing; inside the panel --topbar-h is 0 (see panelClass).
export const rootClass =
  "group/shell @container/x-shell relative flex h-[var(--x-shell-h)] w-full flex-col overflow-hidden bg-bg-canvas text-body text-fg-default [--x-shell-h:100dvh] [--x-topbar-h:var(--topbar-h)]";

export const skipLinkClass =
  "sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-topbar focus:rounded-control focus:border focus:border-border-default focus:bg-bg-surface focus:px-3 focus:py-2 focus:text-body-medium focus:text-fg-default focus-visible:[outline:var(--focus-w)_solid_var(--brand)]";

export const topBarClass =
  "relative z-topbar flex h-[calc(var(--topbar-h)+var(--safe-t))] shrink-0 min-w-0 items-center gap-2 border-b border-border-default bg-bg-surface pt-safe pr-[calc(var(--space-3)+var(--safe-r))] pl-[calc(var(--space-3)+var(--safe-l))]";

export const menuButtonClass =
  "hidden -ms-2 size-[var(--target-touch)] @max-[768px]/x-shell:inline-flex";

export const spacerClass = "flex-1";

// Scope switcher: one 32px trigger, Organization then Tenant (SHL-14).
export const scopeTriggerClass = `inline-flex h-control min-w-0 cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent px-2 text-body-medium text-fg-default transition-colors duration-fast ease-std hover:bg-bg-subtle ${ring}`;
export const scopeOrgClass = "text-fg-muted @max-[768px]/x-shell:hidden";
export const scopeSepClass = "text-fg-subtle @max-[768px]/x-shell:hidden";
export const scopeTenantClass = "max-w-[160px] truncate";

export const topSearchClass =
  "max-w-full @max-[1279.98px]/x-shell:w-[200px] @max-[1279.98px]/x-shell:min-w-0 @max-[768px]/x-shell:hidden";
export const topSearchIconClass = "hidden @max-[768px]/x-shell:inline-flex";

export const bodyClass = "flex min-h-0 flex-1";

// Menu and rail are columns beside the content, as tall as the body; the menu scrolls inside itself (G-70, G-96).
const column = "z-sidebar min-h-0 shrink-0 flex-col bg-bg-canvas";

export const menuClass = `${column} hidden w-menu min-h-0 p-2 @cq-xl/x-shell:group-data-[state=open]/shell:flex`;

export const railClass = `${column} hidden w-rail items-center [gap:2px] py-2 @min-[768px]/x-shell:flex @cq-xl/x-shell:group-data-[state=open]/shell:hidden`;

export const railItemClass = `relative grid h-[var(--rail-item-h)] w-[var(--rail-item-w)] shrink-0 cursor-pointer place-items-center rounded-control border border-transparent bg-transparent text-fg-muted transition-colors duration-fast ease-std hover:not-data-[current]:bg-bg-subtle hover:not-data-[current]:text-fg-default pointer-coarse:size-[var(--target-touch)] data-[current]:border-border-default data-[current]:bg-bg-canvas data-[current]:text-brand ${ring}`;

export const railDotClass =
  "pointer-events-none absolute [top:3px] [right:3px] rounded-[1px]";

export const railRuleClass = "my-1 h-px w-8 shrink-0 bg-border-default";

export const railExpandClass =
  "mt-auto hidden @cq-xl/x-shell:group-data-[state=closed]/shell:inline-flex";

export const searchLinkClass = `flex h-control w-full shrink-0 cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent px-2 text-left text-body-strong text-fg-default no-underline transition-colors duration-fast ease-std hover:bg-bg-subtle data-[current]:text-brand ${ring}`;

export const ruleClass = "mx-1 my-2 h-px shrink-0 bg-border-default";

// The list scrolls; a 2px pad on the top and sides (offset by a negative margin, so the box does not move) keeps the ring of the first item from being clipped (G-95). The bottom edge is left as in the specimen.
export const navListClass =
  "[margin:-2px_-2px_0] min-h-0 flex-1 overflow-y-auto overscroll-contain [padding:2px_2px_0] [[data-short]_&]:flex-none [[data-short]_&]:overflow-visible";

export const sectionClass = "[margin-top:10px] first:[margin-top:0]";

export const headingClass = `group/head flex h-control w-full cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent px-2 text-left text-body-strong text-fg-default transition-colors duration-fast ease-std hover:bg-bg-subtle ${ring}`;
export const headingIconClass =
  "grid shrink-0 place-items-center text-fg-muted data-[current]:text-brand";
export const chevronClass =
  "grid shrink-0 place-items-center text-fg-subtle transition-transform duration-collapse ease-in-out group-data-[state=closed]/head:-rotate-90";

export const listClass = "m-0 list-none p-0";

export const subLinkClass = `flex h-menu-link items-center gap-2 rounded-control border border-solid border-transparent pr-2 pl-[calc(var(--space-2)*2+18px)] text-crumb whitespace-nowrap text-fg-muted no-underline transition-colors duration-fast ease-std [margin-top:2px] pointer-coarse:[margin-top:0] hover:not-aria-[current=page]:bg-bg-subtle hover:not-aria-[current=page]:text-fg-default aria-[current=page]:border-border-default aria-[current=page]:bg-bg-surface aria-[current=page]:text-fg-default aria-[current=page]:[font-weight:600] ${ring}`;
export const flyoutLinkClass = "pl-8";
// An entry for a page that does not exist yet: same box as a link, disabled colors, no hover.
export const unavailableLinkClass = `flex h-menu-link cursor-not-allowed items-center gap-2 rounded-control border border-solid border-transparent pr-2 pl-[calc(var(--space-2)*2+18px)] text-crumb whitespace-nowrap text-fg-disabled [margin-top:2px] pointer-coarse:[margin-top:0] ${ring}`;

// The count is plain text in the menu (contract 5.3: `--fg-subtle` on canvas), so the CountBadge fill, padding and pill
// height are removed by className; the number, the glyph, the overflow and the screen reader text stay the badge's.
export const countClass =
  "ms-auto h-4 min-w-0 bg-transparent p-0 text-mono-small text-fg-subtle";
export const attentionCountClass =
  "ms-auto h-4 min-w-0 gap-1 bg-transparent p-0 text-small-strong-mono text-verdict-quarantine";
export const headingCountClass =
  "h-4 min-w-0 gap-1 bg-transparent p-0 text-small-strong-mono text-verdict-quarantine ms-auto";

export const footerClass =
  "flex shrink-0 items-center justify-between px-2 pt-2 text-small text-fg-subtle";
export const footerControlClass =
  "cursor-pointer border-0 bg-transparent p-0 text-left text-small text-fg-subtle no-underline hover:text-fg-default focus-visible:[outline:var(--focus-w)_solid_var(--brand)] focus-visible:[outline-offset:var(--focus-offset)]";
export const collapseControlClass =
  "hidden h-4 items-center gap-1 @cq-xl/x-shell:inline-flex";

// Beside the menu or rail the panel runs to the right edge with no cap (owner decision, see the spec feedback notes).
export const contentClass =
  "flex min-h-0 min-w-0 flex-1 flex-col pb-4 pl-2 @max-[768px]/x-shell:px-4";
export const contentInnerClass = "flex min-h-0 w-full flex-1 flex-col";

// The panel is the one scroller. Its padding is on `panelBodyClass`, inside it, so a sticky bar sticks to the panel's
// own edge and not 16px in. --x-panel-pad is that padding, so a sticky bar can bleed to the panel edges. The top bar
// is above the panel, not over its content, so offsets that clear it are zero in here (--x-topbar-h keeps its height).
export const panelClass =
  "@container/vp [--x-panel-pad:var(--space-4)] [--topbar-h:0px] min-h-0 min-w-0 flex-1 scroll-pt-[var(--x-sticky-stack-h,0px)] overflow-y-auto overscroll-contain rounded-panel border border-border-default bg-bg-surface text-body text-fg-default outline-none @min-[768px]/x-shell:rounded-r-none @min-[768px]/x-shell:border-r-0";
// The page content is capped at the content width and centered, so on an ultrawide screen tables, banners and forms are
// not stretched across it. The package browser has a list and a detail of its own and takes the whole panel.
export const panelBodyClass =
  "mx-auto w-full max-w-content py-4 px-[var(--x-panel-pad)] has-[[data-slot=package-browser]]:max-w-none";

export const flyoutClass = "w-flyout p-2 text-body text-fg-default";
export const flyoutHeadingClass =
  "flex h-control items-center gap-2 px-2 text-body-strong text-fg-default";
export const flyoutIconClass = "grid shrink-0 place-items-center text-fg-muted";

// Drawer: left side, `--menu-drawer-w`, canvas fill (SHL-12). The size is inline (no width utility merges with `w-drawer`).
export const drawerPanelClass =
  "right-auto left-0 flex flex-col gap-0 border-s-0 border-e border-border-default bg-bg-canvas px-2 pb-2 shadow-menu starting:-translate-x-[100%] @max-[639.98px]/vp:pe-2";
export const drawerScrollClass =
  "flex min-h-0 flex-1 flex-col text-body text-fg-default [[data-short]_&]:overflow-y-auto";
export const drawerHeaderClass =
  "flex h-[var(--topbar-h)] shrink-0 items-center gap-2 px-1";
export const drawerCloseClass = "ms-auto size-[var(--target-touch)]";

// Scope switcher popover.
export const scopePopClass = "w-[280px] max-w-full p-2";
export const scopeHeadingClass =
  "mx-2 mt-2 mb-1 text-overline tracking-[0.06em] text-fg-subtle uppercase";
export const scopeMonoClass = "[font-family:var(--font-mono)] tabular-nums";
export const scopeOptionClass = `flex h-control w-full cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent px-2 text-left text-body text-fg-default no-underline hover:bg-bg-subtle aria-selected:bg-brand-tint data-[highlighted]:bg-bg-subtle ${ring}`;

export const drawerWidth = {
  width: "min(var(--menu-drawer-w), calc(100% - 40px))",
} as const;
