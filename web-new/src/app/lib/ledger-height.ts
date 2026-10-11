// The height a page's main ledger may take before it scrolls inside itself: at least 36rem, and on a tall window as much
// as is left under the page header and filters (20rem), so a table is not cut short when there is room for it.
export const LEDGER_MAX_H =
  "max-h-[max(36rem,calc(100dvh-var(--x-topbar-h,0px)-var(--safe-t,0px)-20rem))]";
