/**
 * Every table on this page is a bounded region (R-30 `scroll="self"`): the table is at most this tall and scrolls
 * inside itself, its header sticky in that region, so no table can make the page long. Above 200 rows the table
 * also virtualizes (R-29 `virtualize: "auto"`), so the number of rendered rows stays bounded too.
 */
export const BOUNDED = "max-h-[28rem] isolate";
// `isolate`: the table's sticky header (layer z-sticky) stays inside the table's own stacking context, so the sticky page
// header (same layer, earlier in the DOM) is above it, not beside it.
