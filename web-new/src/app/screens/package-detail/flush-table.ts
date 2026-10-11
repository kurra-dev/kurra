// A table inside a flush panel: the panel already has the border and the rounded corners, and the line under the last
// row would double the panel's own edge (or the pager's top border), so the table draws neither.
export const FLUSH_TABLE =
  "rounded-none border-0 [&_[data-slot=table-body]>[data-slot=table-row]:last-child]:border-b-0";
