// Whole literals so Tailwind sees them (CC-30). Columns: 7fr 3fr until the sidebar would pass 420px (R-21).
export const detailLayoutClass =
  "flex w-full max-w-content flex-col gap-4 @cq-lg/vp:gap-6";

export const detailLayoutHeaderClass = "flex min-w-0 flex-col";

export const detailLayoutBodyClass =
  "grid grid-cols-1 gap-y-4 @cq-lg/vp:grid-cols-[minmax(0,1fr)_minmax(0,min(calc((100%_-_var(--detail-gap))*3/10),var(--detail-sidebar-max)))] @cq-lg/vp:gap-x-6 @cq-lg/vp:gap-y-0";

export const detailLayoutMainClass = "min-w-0";

export const detailLayoutSidebarClass =
  "flex min-w-0 flex-col gap-4 self-start";

// Overline label above the facts; the list draws its own box in the description-list, so the panel resets it.
export const detailLayoutPanelClass = "min-w-0";

export const detailLayoutPanelTitleClass =
  "text-overline uppercase tracking-[0.06em] text-fg-subtle";

export const detailLayoutPanelTitleRowClass = "px-3 pt-3 pb-1";

export const detailLayoutPanelBodyClass =
  "px-3 pb-2 [&_[data-slot=description-list]]:rounded-none [&_[data-slot=description-list]]:border-0 [&_[data-slot=description-list]]:bg-transparent [&_[data-slot=description-list]]:p-0";

// G-63: under 480 the ready rows stack label over value (50px); the skeleton rows keep that height.
export const detailLayoutSkeletonListClass =
  "[&>[data-slot=description-list-item]]:@max-[480px]/x-description-list:min-h-[50px]";
